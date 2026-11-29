package launchpad

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

const fixtureWindowsRoot = `C:\Windows`
const fixturePrograms = `C:\Program Files`
const fixtureWindowsConfig = `C:\ProgramData\ssh\sshd_config`
const fixtureSSHD = fixturePrograms + `\OpenSSH-Win64\sshd.exe`

func TestWindowsServiceRegistrationControlsConfigAndListener(t *testing.T) {
	cases := []struct {
		label   string
		command string
		blocked bool
	}{
		{"Windows capability", `C:\Windows\System32\OpenSSH\sshd.exe`, false},
		{"Win32-OpenSSH MSI", `"` + fixtureSSHD + `"`, false},
		{"explicit stock config", `"` + fixtureSSHD + `" -f "C:\ProgramData\ssh\sshd_config"`, false},
		{"custom config", `"` + fixtureSSHD + `" -f D:\fixtures\other.conf`, true},
		{"unsupported executable", `D:\SSHD\sshd.exe`, true},
		{"ambiguous executable", fixtureSSHD, true},
		{"unexpected flag", `"` + fixtureSSHD + `" -o PasswordAuthentication=yes`, true},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			registration := windowsSSHRegistration{
				Installed: true, Running: true, PathName: tc.command, ListenersChecked: true, ProcessID: 42,
				Listeners: []windowsSSHSocket{{22, 42}},
			}
			s := healthySnapshot(PlatformWindows)
			s.SSHServer, s.SSHService, s.SSHPort = windowsSSHServiceEvidence(registration, 22, fixtureWindowsRoot, []string{fixturePrograms}, fixtureWindowsConfig)
			plan := (Planner{}).Build(DefaultProfile(), s)
			if tc.blocked {
				if len(plan.Blockers) == 0 || len(plan.Actions) != 0 {
					t.Fatalf("unsupported registration did not stop Apply: %+v", plan)
				}
				if path, _ := sshValidationCommand(s, "-T"); path != "" {
					t.Fatalf("would execute unknown service binary %q", path)
				}
				return
			}
			path, args := sshValidationCommand(s, "-t")
			if s.SSHPort != 22 || !s.SSHService.ListenerOwned || path != s.SSHServer.Path ||
				!slices.Equal(args, []string{"-t", "-f", fixtureWindowsConfig}) ||
				(strings.Contains(tc.command, "OpenSSH-Win64") && path != fixtureSSHD) {
				t.Fatalf("service proof or validation invocation mismatch: %+v %q %v", s.SSHService, path, args)
			}
			config := configureSSHAction(DefaultProfile(), s)
			if !strings.Contains(config.Command[len(config.Command)-1], path) ||
				!strings.Contains(config.Command[len(config.Command)-1], "Win32_Service") {
				t.Fatalf("config action ignores registered binary/config: %v", config)
			}
		})
	}

	r := windowsSSHRegistration{
		Installed: true, Running: true, PathName: `"` + fixtureSSHD + `"`, ProcessID: 42, ListenersChecked: true,
		Listeners: []windowsSSHSocket{{22, 42}, {22, 64}, {2222, 42}},
	}
	_, service, _ := windowsSSHServiceEvidence(r, 22, fixtureWindowsRoot, []string{fixturePrograms}, fixtureWindowsConfig)
	if !service.ListenerConflict || service.ListenerOwned {
		t.Fatalf("a socket on the configured port is not owned by Win32_Service PID: %+v", service)
	}
}

func TestWindowsTargetOnlyKeepsInitiatingIdentityAcrossElevation(t *testing.T) {
	p := DefaultProfile()
	p.SSH.PublicKeys = []string{syntaxTestPublicKey}
	home := filepath.Join(t.TempDir(), "standard-user")
	standard := &resolvedWindowsTarget{
		Name: "standard-user", Home: home,
		WindowsTarget: WindowsTarget{SID: "S-1-5-21-1000-1001-1002-1003"},
	}
	snapshot := healthySnapshot(PlatformWindows)
	snapshot.IsAdministrator = true // The UAC credentials belong to someone else.
	snapshot.TargetUser = standard.Name
	snapshot.windowsTarget = standard
	snapshot.windowsStockAdminMatch = true
	snapshot.AuthorizedKeysMatch = false
	if err := selectWindowsKeyPolicy(&snapshot, p); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(home, ".ssh", "authorized_keys")
	if snapshot.SSHAuthorizedKeysFile != want || snapshot.SSHAdminScopeDrift {
		t.Fatalf("admin token changed the initiating user's key path: %+v", snapshot)
	}
	action := configureKeysAction(p, snapshot)
	script := strings.Join(action.Command, " ")
	if !strings.Contains(script, want) || !strings.Contains(script, standard.SID) ||
		strings.Contains(script, "GetCurrent().User") || strings.Contains(script, "administrators_authorized_keys") {
		t.Fatalf("key setup must use original home and SID: %s", script)
	}

	// The same target when it is an administrator must get a per-user
	// exception above the existing group policy, instead of using that file.
	snapshot.TargetUserIsAdmin = true
	if err := selectWindowsKeyPolicy(&snapshot, p); err != nil {
		t.Fatal(err)
	}
	if snapshot.SSHAuthorizedKeysFile != want || !snapshot.SSHAdminScopeDrift {
		t.Fatalf("administrator target was not isolated: %+v", snapshot)
	}
	block := windowsTargetMatchBlock(p, snapshot)
	if !strings.Contains(block, `Match User "standard-user"`) || strings.Contains(block, "administrators_authorized_keys") {
		t.Fatalf("not a narrow, per-user policy: %s", block)
	}
	plan := (Planner{}).Build(p, snapshot)
	if len(plan.Blockers) != 0 || len(plan.Actions) < 2 || plan.Actions[0].Operation != "configure_keys" || plan.Actions[1].Operation != "configure_sshd" {
		t.Fatalf("keys must exist before the user scope changes: %+v", plan)
	}

	p.SSH.AdminAccessMode = AdminShared
	if err := selectWindowsKeyPolicy(&snapshot, p); err != nil || !windowsSharedKeyFile(snapshot) {
		t.Fatalf("shared admin file must require explicit opt-in: %v %+v", err, snapshot)
	}
	if shared := (Planner{}).Build(p, snapshot); !strings.Contains(strings.Join(shared.Warnings, " "), "multiple Windows administrator accounts") {
		t.Fatalf("shared access must be prominent in the plan: %+v", shared)
	}
}

func TestWindowsSourcePolicyOnlyAllowsLiteralManagedTarget(t *testing.T) {
	config := filepath.Join(t.TempDir(), "sshd_config")
	const stock = "Match Group administrators\n    AuthorizedKeysFile __PROGRAMDATA__/ssh/administrators_authorized_keys\n"
	target := Snapshot{Platform: PlatformWindows, TargetUser: "示例用户", TargetUserIsAdmin: true, windowsStockAdminMatch: true}
	block := windowsTargetMatchBlock(DefaultProfile(), target)
	if err := os.WriteFile(config, []byte(block+stock), 0o600); err != nil {
		t.Fatal(err)
	}
	evidence, err := readSSHPolicyEvidence(config, PlatformWindows)
	if err != nil || !evidence.windowsStockAdmin || evidence.windowsAdminTarget != "示例用户" {
		t.Fatalf("managed policy lost its target: %+v %v", evidence, err)
	}
	for _, bad := range []string{
		strings.ReplaceAll(block, "示例用户", "*") + stock,
		strings.ReplaceAll(block, "AuthorizedKeysFile .ssh/authorized_keys", "PasswordAuthentication yes") + stock,
		block,
		"Match User example\n    AuthorizedKeysFile .ssh/authorized_keys\n",
	} {
		if err := os.WriteFile(config, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := inspectSSHPolicy(config, PlatformWindows); err == nil {
			t.Fatalf("unsupported Match reached the planner: %q", bad)
		}
	}
}

func TestPublicKeyValidationRejectsMalformedAndWeakBlobs(t *testing.T) {
	weak, err := ssh.NewPublicKey(&rsa.PublicKey{N: new(big.Int).SetBit(big.NewInt(17), 1023, 1), E: 65537})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{
		"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAE=", // Length field claims 32 bytes; one byte follows.
		"ssh-ed25519 not-a-key",
		strings.Replace(syntaxTestPublicKey, "ssh-ed25519", "ssh-rsa", 1),
		"# comment\n" + syntaxTestPublicKey,
		"command=\"example\" " + syntaxTestPublicKey,
		string(ssh.MarshalAuthorizedKey(weak)),
	} {
		if err := ValidatePublicKey(value); err == nil {
			t.Fatalf("accepted unsupported or malformed key %q", value)
		}
	}
	if err := ValidatePublicKey(syntaxTestPublicKey); err != nil {
		t.Fatal(err)
	}
}

func TestFirewallPolicyInventoryAndConfidence(t *testing.T) {
	const legacy = "OpenSSH-Server-In-TCP"
	scopes := "100.64.0.0/10,fd7a:115c:a1e0::/48"
	rows := []FirewallRuleEvidence{
		{Name: managedFirewallRuleName(22), ExactPort: true, LocalPort: "22", Protocol: "TCP", Scope: scopes, PolicySource: "Local"},
		{Name: legacy, ExactPort: true, LocalPort: "22", Protocol: "TCP", Scope: "Any", PolicySource: "Local"},
		{Name: "GPO-managed-example", ExactPort: true, LocalPort: "22", Protocol: "TCP", Scope: "Any", PolicySource: "GroupPolicy"},
		{Name: "concrete-AppContainer", Package: "S-1-15-2-42-123", Protocol: "Any", LocalPort: "Any", Scope: "Any"},
		{Name: "unknown-package", Package: "S-1-15-2-unrecognized", Protocol: "Any", LocalPort: "Any", Scope: "Any"},
		{Name: "other-program", Program: `C:\Windows\not-sshd.exe`, Protocol: "Any", LocalPort: "Any", Scope: "Any"},
	}
	state := classifyWindowsFirewall(rows, 22)
	state.Enabled = true
	if !slices.Equal(state.ConflictingRules, []string{legacy}) ||
		!slices.Equal(state.UnresolvedBroadRules, []string{"GPO-managed-example", "unknown-package"}) {
		t.Fatalf("ignored or auto-selected the wrong rules: %+v", state)
	}
	s := healthySnapshot(PlatformWindows)
	s.Firewall = state
	p := DefaultProfile()
	if plan := (Planner{}).Build(p, s); len(plan.Blockers) == 0 || hasOperation(plan.Actions, "configure_firewall") {
		t.Fatalf("strict attempted to handle a foreign broad rule: %+v", plan)
	}
	p.Exposure.FirewallPolicy = FirewallScopedAssist
	plan := (Planner{}).Build(p, s)
	if len(plan.Blockers) != 0 {
		t.Fatalf("scoped assist must keep unrelated rules: %+v", plan)
	}
	count := 0
	for _, action := range plan.Actions {
		if action.Operation != "configure_firewall" {
			continue
		}
		count++
		script := strings.Join(action.Command, " ")
		if !strings.Contains(script, legacy) || strings.Contains(script, "GPO-managed-example") || strings.Contains(script, "unknown-package") {
			t.Fatalf("unexpected compatibility rule selection: %s", script)
		}
	}
	if count != 1 {
		t.Fatal("expected one owned firewall operation")
	}
	s.Firewall = classifyWindowsFirewall(rows[:1], 22)
	s.Firewall.Enabled = true
	s.SSHService.ListenerChecked, s.SSHService.ListenerOwned, s.SSHService.ProcessID = true, true, 42
	s.TargetUser, s.HostKeys = "示例用户", fixtureHostKeys(t)
	engine := NewEngine(nil)
	engine.Probe = &sequenceProbe{snapshots: []Snapshot{s}}
	for _, tc := range []struct {
		policy FirewallPolicy
		want   FirewallConfidence
	}{
		{FirewallStrict, FirewallStrictScoped},
		{FirewallScopedAssist, FirewallScopedForeignPreserved},
		{FirewallNone, FirewallUnmanaged},
	} {
		p.Exposure.FirewallPolicy = tc.policy
		report, err := engine.Verify(context.Background(), p)
		if err != nil || !report.Success || report.FirewallConfidence != tc.want ||
			report.Connection == nil || strings.Contains(report.Connection.SSHCommand, "-l") {
			t.Fatalf("%q: incorrect confidence or connection %+v: %v", tc.policy, report, err)
		}
	}
	s.SSHService.ListenerOwned = false
	engine.Probe = &sequenceProbe{snapshots: []Snapshot{s}}
	report, err := engine.Verify(context.Background(), p)
	if err == nil || report.ExitCode != ExitVerificationFailed || report.Connection != nil {
		t.Fatalf("Verify trusted config without listener PID evidence: %+v %v", report, err)
	}
}

func fixtureHostKeys(t *testing.T) []HostKey {
	t.Helper()
	path := filepath.Join(t.TempDir(), "custom service host key")
	// Only the public companion exists, per the read-only Verify contract.
	if err := os.WriteFile(path+".pub", []byte(syntaxTestPublicKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	effective := parseEffectiveSSHConfig([]byte("hostkey " + path + "\nhostkey " + path + "\n"))
	keys := readHostKeys(effective.HostKeyPaths, PlatformLinux)
	want, err := publicKeyFingerprint(syntaxTestPublicKey)
	if err != nil || len(keys) != 1 || keys[0].Fingerprint != want || strings.Contains(keys[0].PublicKey, "controller") {
		t.Fatalf("effective host key was not pinned: %+v %v", keys, err)
	}
	return keys
}

func TestConnectionFormattingAndReportRedaction(t *testing.T) {
	keys := fixtureHostKeys(t)
	for _, login := range []string{"example-user", "示例用户"} {
		result, err := FormatConnectionInfo(login, "100.64.0.42", 2222, keys)
		if err != nil || !strings.Contains(result.SSHConfig, `User "`+login+`"`) ||
			!strings.Contains(result.SSHConfig, "IdentityFile") || !strings.Contains(result.Text(), keys[0].Fingerprint) {
			t.Fatalf("connection handoff lost fields: %+v %v", result, err)
		}
		ascii := login == "example-user"
		if strings.Contains(result.SSHCommand, " -l ") != ascii || strings.Contains(result.SSHCommand, "示例用户") {
			t.Fatalf("non-portable shell command for %q: %s", login, result.SSHCommand)
		}
		report := RedactReport(Report{Connection: &result, Snapshot: &Snapshot{HostKeys: keys}})
		if report.Connection != nil || len(report.Snapshot.HostKeys) != 0 {
			t.Fatal("the optional support export must omit device connection identity")
		}
	}
	if _, err := FormatConnectionInfo("example\nProxyCommand unwanted", "100.64.0.42", 22, keys); err == nil {
		t.Fatal("line break accepted in OpenSSH config")
	}
}

type msiTestExitCode int

func (c msiTestExitCode) Error() string { return fmt.Sprintf("exit %d", c) }
func (c msiTestExitCode) ExitCode() int { return int(c) }

func TestMSIRetryAndRebootCodes(t *testing.T) {
	for _, tc := range []struct {
		codes  []msiTestExitCode
		reboot bool
		failed bool
	}{
		{[]msiTestExitCode{1618, 1618, 3010}, true, false},
		{[]msiTestExitCode{1641}, true, false},
		{[]msiTestExitCode{1618, 0}, false, false},
		{[]msiTestExitCode{1618, 1618, 1618}, false, true},
		{[]msiTestExitCode{1603}, false, true},
	} {
		var delays []time.Duration
		attempts := 0
		runner := regressionRunner(func(_ context.Context, command []string, _ io.Writer) error {
			if len(command) < 5 || !strings.HasSuffix(command[0], "msiexec.exe") || !slices.Contains(command, "/norestart") {
				t.Fatalf("unexpected native installer invocation: %v", command)
			}
			code := tc.codes[attempts]
			attempts++
			if code == 0 {
				return nil
			}
			return code
		})
		exec := Executor{Delay: func(_ context.Context, d time.Duration) error { delays = append(delays, d); return nil }}
		reboot, err := exec.runWindowsMSI(context.Background(), runner, []string{"synthetic.msi"}, io.Discard)
		if reboot != tc.reboot || (err != nil) != tc.failed || attempts != len(tc.codes) {
			t.Fatalf("incorrect MSI exit handling; %v -> %v %v %d", tc.codes, reboot, err, attempts)
		}
		for i, delay := range delays {
			if delay != (2*time.Second)<<i {
				t.Fatalf("unexpected Windows Installer backoff: %v", delays)
			}
		}
	}
}

func TestMSISignatureFailureNeverExecutesInstaller(t *testing.T) {
	dir := t.TempDir()
	artifact := filepath.Join(dir, "synthetic.msi")
	body := []byte("synthetic Windows installer fixture")
	if err := os.WriteFile(artifact, body, 0o600); err != nil {
		t.Fatal(err)
	}
	profile := DefaultProfile()
	profile.Download.Strategy = "offline"
	profile.Download.OfflineBundle = artifact
	profile.Download.OfflineSHA256 = fmt.Sprintf("%x", sha256.Sum256(body))
	action := installTailscaleAction(profile, Snapshot{Platform: PlatformWindows})
	calls := 0
	executor := Executor{
		AdministratorCheck: func(context.Context, Platform) bool { return true },
		Runner: regressionRunner(func(_ context.Context, args []string, _ io.Writer) error {
			calls++
			script := strings.Join(args, " ")
			if !strings.Contains(script, "Get-AuthenticodeSignature") || !strings.Contains(script, msiPublisherTailscale) ||
				!strings.Contains(script, "payload.msi") || strings.Contains(script, artifact) {
				t.Fatalf("unsigned artifact reached process execution or signature omitted: %v", args)
			}
			return errors.New("invalid fixture signer")
		}),
	}
	report, err := executor.Apply(context.Background(), profile, Plan{Platform: PlatformWindows, Actions: []Action{action}}, ApplyOptions{Confirmed: true, JournalDir: dir})
	if err == nil || report.ExitCode != ExitDownloadFailure || calls != 1 ||
		len(report.Results) != 1 || report.Results[0].Status != "not-started" {
		t.Fatalf("signature rejection must happen before the mutation: %+v %v", report, err)
	}
}

func TestScopedFirewalldPreservesUnrelatedDriftAndNeverReloads(t *testing.T) {
	p := DefaultProfile()
	p.Exposure.FirewallPolicy = FirewallScopedAssist
	s := healthySnapshot(PlatformLinux)
	s.Firewall = FirewallState{Provider: "firewall-cmd", Checked: true, Enabled: true, PartialScopes: []string{"203.0.113.0/24"}}
	withPartial := (Planner{}).Build(p, s)
	if len(withPartial.Blockers) != 0 || !hasOperation(withPartial.Actions, "configure_firewall") {
		t.Fatalf("scoped rules should still be planned: %+v", withPartial)
	}
	for _, action := range withPartial.Actions {
		for _, command := range [][]string{action.Command, action.RollbackCommand} {
			script := strings.Join(command, " ")
			if strings.Contains(script, "--reload") || strings.Contains(script, "203.0.113.0") {
				t.Fatalf("scoped assist would alter unrelated state: %s", script)
			}
		}
	}
	s.Firewall.InventoryError = "diagnostic timed out"
	if after := (Planner{}).Build(p, s); after.Digest != withPartial.Digest {
		t.Fatal("optional diagnostics must not invalidate plan confirmation")
	}
	s.Firewall.PartialScopes = []string{"100.64.0.0/10"}
	if affected := (Planner{}).Build(p, s); len(affected.Blockers) == 0 {
		t.Fatal("unknown preimage of a desired rule must be cleared before mutation")
	}
}
