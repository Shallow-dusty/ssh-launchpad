package launchpad

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func healthySnapshot(platform Platform) Snapshot {
	snapshot := Snapshot{
		Timestamp:                 time.Now(),
		Platform:                  platform,
		IsAdministrator:           true,
		SessionTransport:          "local",
		PackageManager:            "apt-get",
		SSHClient:                 Capability{Installed: true},
		SSHServer:                 Capability{Installed: true},
		SSHService:                ServiceState{Name: "sshd", Installed: true, Running: true, StartPolicy: "enabled"},
		SSHPort:                   22,
		SSHConfigValid:            true,
		SSHAuthenticationChecked:  true,
		SSHPasswordAuthentication: false,
		SSHPubkeyAuthentication:   true,
		AuthorizedKeysChecked:     true,
		AuthorizedKeysMatch:       true,
		AuthorizedKeysCount:       1,
		Tailscale:                 TransportState{Installed: true, Online: true, IP: "100.64.0.1"},
		Firewall:                  FirewallState{Checked: true, Enabled: true, Provider: "ufw", Ports: []int{22}, Scopes: []string{"100.64.0.0/10 fd7a:115c:a1e0::/48"}},
	}
	switch platform {
	case PlatformWindows:
		snapshot.Firewall.Provider = "windows-firewall"
	case PlatformMacOS:
		snapshot.Firewall.Provider = "application-firewall"
	}
	return snapshot
}

func TestPlannerIsIdempotentWhenStateMatches(t *testing.T) {
	p := DefaultProfile()
	plan := (Planner{}).Build(p, healthySnapshot(PlatformLinux))
	if !plan.NoChanges || len(plan.Actions) != 0 {
		t.Fatalf("expected no-op plan, got %#v", plan.Actions)
	}
}

func TestPlannerPhasesPackageInstallBeforeConfiguration(t *testing.T) {
	p := DefaultProfile()
	p.SSH.Port = 2222
	s := healthySnapshot(PlatformWindows)
	s.SSHServer = Capability{}
	s.SSHService = ServiceState{Name: "sshd"}
	s.Firewall = FirewallState{Checked: true, Enabled: true, Provider: "windows-firewall"}
	plan := (Planner{}).Build(p, s)
	got := map[string]bool{}
	for _, action := range plan.Actions {
		got[action.Layer] = true
	}
	if !got["ssh-packages"] || len(got) != 1 || len(plan.Warnings) == 0 {
		t.Fatalf("installation must finish with a re-check, not stale config mutations: %+v", plan)
	}
}

func TestPlannerDetectsSelfCut(t *testing.T) {
	p := DefaultProfile()
	p.SSH.Port = 2222
	s := healthySnapshot(PlatformLinux)
	s.SessionTransport = "ssh"
	s.selinuxValidatedPort = p.SSH.Port
	plan := (Planner{}).Build(p, s)
	if !plan.SelfCutDetected {
		t.Fatal("expected self-cut detection")
	}
	for _, action := range plan.Actions {
		if action.Operation == "configure_sshd" && !action.SelfCutRisk {
			t.Fatal("sshd configuration should be marked as self-cut risk")
		}
	}
}

func TestAuthorizedKeysCommandsRejectSymlinkTargets(t *testing.T) {
	profile := DefaultProfile()
	profile.SSH.PublicKeys = []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEB controller"}
	snapshot := healthySnapshot(PlatformLinux)
	snapshot.AuthorizedKeysMatch = false
	plan := (Planner{}).Build(profile, snapshot)
	for _, action := range plan.Actions {
		if action.Operation != "configure_keys" {
			continue
		}
		command := strings.Join(action.Command, " ")
		rollback := strings.Join(action.RollbackCommand, " ")
		for _, guard := range []string{"[ -L \"$ssh_dir\" ]", "[ -L \"$path\" ]", "mktemp", "set -C"} {
			if !strings.Contains(command, guard) {
				t.Fatalf("authorized_keys command lacks %q symlink-safe guard: %s", guard, command)
			}
		}
		if !strings.Contains(rollback, "[ -L \"$path\" ]") || !strings.Contains(rollback, "[ -L \"$backup\" ]") {
			t.Fatalf("authorized_keys rollback lacks symlink-safe guards: %s", rollback)
		}
		return
	}
	t.Fatal("configure_keys action missing")
}

func TestConfigureSSHRestartsOnlyAnAlreadyRunningService(t *testing.T) {
	profile := DefaultProfile()
	profile.SSH.Port = 2222
	running := healthySnapshot(PlatformWindows)
	plan := (Planner{}).Build(profile, running)
	for _, action := range plan.Actions {
		if action.Operation == "configure_sshd" {
			if !strings.Contains(strings.Join(action.Command, " "), "Restart-Service sshd") {
				t.Fatal("running sshd must restart after a validated config change")
			}
			if !strings.Contains(strings.Join(action.RollbackCommand, " "), "Copy-Item -LiteralPath $b -Destination $p") {
				t.Fatal("config restart failure must restore the backup")
			}
			return
		}
	}
	t.Fatal("configure_sshd action missing")
}

func TestFirewallCommandIsPortAndScopeAware(t *testing.T) {
	p := DefaultProfile()
	p.SSH.Port = 2222
	s := healthySnapshot(PlatformWindows)
	s.Firewall = FirewallState{Checked: true, Enabled: true, Provider: "windows-firewall"}
	plan := (Planner{}).Build(p, s)
	for _, action := range plan.Actions {
		if action.Operation == "configure_firewall" {
			command := strings.Join(action.Command, " ")
			if !strings.Contains(command, "2222") || !strings.Contains(command, "100.64.0.0/10") {
				t.Fatalf("firewall command is not port/scope aware: %s", command)
			}
			if action.Params["port"] != "2222" {
				t.Fatalf("firewall action did not expose its port to CLI renderers: %#v", action.Params)
			}
			return
		}
	}
	t.Fatal("firewall action not found")
}

func TestFirewallIsConfiguredBeforeStartingANewSSHService(t *testing.T) {
	profile := DefaultProfile()
	snapshot := healthySnapshot(PlatformWindows)
	snapshot.SSHService.Running = false
	snapshot.Firewall = FirewallState{Checked: true, Enabled: true, Provider: "windows-firewall"}
	plan := (Planner{}).Build(profile, snapshot)
	firewallIndex, serviceIndex := -1, -1
	for index, action := range plan.Actions {
		switch action.Operation {
		case "configure_firewall":
			firewallIndex = index
		case "enable_sshd":
			serviceIndex = index
		}
	}
	if firewallIndex < 0 || serviceIndex < 0 || firewallIndex > serviceIndex {
		t.Fatalf("firewall must precede service start: %#v", plan.Actions)
	}
}

func TestPlannerSupportsAllDeclaredPlatforms(t *testing.T) {
	p := DefaultProfile()
	for _, platform := range []Platform{PlatformWindows, PlatformLinux, PlatformWSL, PlatformMacOS} {
		s := healthySnapshot(platform)
		s.SSHServer = Capability{}
		plan := (Planner{}).Build(p, s)
		if platform == PlatformMacOS {
			if len(plan.Blockers) == 0 {
				t.Error("missing built-in macOS OpenSSH must ask the operator to restore the system component")
			}
		} else if len(plan.Actions) == 0 {
			t.Errorf("%s produced no install plan", platform)
		}
	}
}

func TestTailnetSetupIsPhasedAndRequiresOnlineTransport(t *testing.T) {
	profile := DefaultProfile()
	profile.Transport.Install = true
	missing := healthySnapshot(PlatformWindows)
	missing.PackageManager = "winget"
	missing.Tailscale = TransportState{}
	plan := (Planner{}).Build(profile, missing)
	if len(plan.Actions) != 1 || plan.Actions[0].Operation != "install_tailscale" {
		t.Fatalf("first phase must install only Tailscale: %#v", plan)
	}
	if len(plan.Blockers) != 0 {
		t.Fatalf("install phase should be executable: %#v", plan.Blockers)
	}

	offline := missing
	offline.Tailscale.Installed = true
	plan = (Planner{}).Build(profile, offline)
	if len(plan.Actions) != 0 || len(plan.Blockers) == 0 || plan.NoChanges {
		t.Fatalf("signed-out Tailscale must block SSH/firewall work: %#v", plan)
	}
}

func TestOfflineTransportInstallerIsHashPinnedInPlan(t *testing.T) {
	profile := DefaultProfile()
	profile.Transport.Install = true
	profile.Download.Strategy = "offline"
	profile.Download.OfflineBundle = `C:\Offline\tailscale.exe`
	profile.Download.OfflineSHA256 = strings.Repeat("a", 64)
	snapshot := healthySnapshot(PlatformWindows)
	snapshot.Tailscale = TransportState{}
	plan := (Planner{}).Build(profile, snapshot)
	if len(plan.Actions) != 1 {
		t.Fatalf("unexpected offline install plan: %#v", plan)
	}
	action := plan.Actions[0]
	if action.Operation != "install_tailscale" || action.Params["artifactPath"] != profile.Download.OfflineBundle || action.Params["artifactSHA256"] != profile.Download.OfflineSHA256 {
		t.Fatalf("offline installer is not bound to path and SHA-256: %#v", action)
	}
}

func TestBroadWindowsFirewallRuleIsAConflict(t *testing.T) {
	profile := DefaultProfile()
	snapshot := healthySnapshot(PlatformWindows)
	snapshot.Firewall.Provider = "windows-firewall"
	snapshot.Firewall.BroadExposure = true
	snapshot.Firewall.ConflictingRules = []string{"OpenSSH-Server-In-TCP"}
	plan := (Planner{}).Build(profile, snapshot)
	for _, action := range plan.Actions {
		if action.Operation == "configure_firewall" {
			command := strings.Join(action.Command, " ")
			if !strings.Contains(command, "OpenSSH-Server-In-TCP") || !strings.Contains(command, "Enabled False") {
				t.Fatalf("conflicting broad rule is not disabled: %s", command)
			}
			return
		}
	}
	t.Fatal("broad exposure should require a replacement firewall rule")
}

func TestInvalidSSHConfigurationAndMissingAuthenticationCannotVerifyAsReady(t *testing.T) {
	profile := DefaultProfile()
	snapshot := healthySnapshot(PlatformLinux)
	snapshot.SSHConfigValid = false
	snapshot.AuthorizedKeysCount = 0
	plan := (Planner{}).Build(profile, snapshot)
	if plan.NoChanges || len(plan.Blockers) == 0 {
		t.Fatalf("invalid config without a usable key must not verify as ready: %#v", plan)
	}
	foundConfigRepair := false
	for _, action := range plan.Actions {
		foundConfigRepair = foundConfigRepair || action.Operation == "configure_sshd"
	}
	if !foundConfigRepair {
		t.Fatal("invalid SSH configuration did not produce a repair action")
	}
}

func TestPortRangeFirewallRuleBlocksApply(t *testing.T) {
	profile := DefaultProfile()
	snapshot := healthySnapshot(PlatformWindows)
	snapshot.Firewall.PortRangeRules = []string{"SSH-range"}
	plan := (Planner{}).Build(profile, snapshot)
	if len(plan.Blockers) == 0 || plan.NoChanges {
		t.Fatalf("a non-exact firewall port range must block Apply: %#v", plan)
	}
}

func TestPortSpecParsingIsConservative(t *testing.T) {
	for _, test := range []struct {
		value    string
		target   int
		includes bool
		exact    bool
		valid    bool
	}{
		{value: "22", target: 22, includes: true, exact: true, valid: true},
		{value: "20-24", target: 22, includes: true, exact: false, valid: true},
		{value: "20-24", target: 25, includes: false, exact: false, valid: true},
		{value: "bad", target: 22, includes: false, exact: false, valid: false},
	} {
		start, end, exact, ok := parsePortSpec(test.value)
		if ok != test.valid || (ok && ((test.includes && (test.target < start || test.target > end)) || (!test.includes && test.target >= start && test.target <= end) || exact != test.exact)) {
			t.Fatalf("parsePortSpec(%q) = %d-%d exact=%v ok=%v", test.value, start, end, exact, ok)
		}
	}
}

func TestFirewallUnknownOrUnexpectedScopeBlocksApply(t *testing.T) {
	profile := DefaultProfile()
	unknown := healthySnapshot(PlatformLinux)
	unknown.Firewall.Checked = false
	plan := (Planner{}).Build(profile, unknown)
	if len(plan.Blockers) == 0 {
		t.Fatal("unknown firewall state must block Apply")
	}

	disabled := healthySnapshot(PlatformLinux)
	disabled.Firewall.Enabled = false
	plan = (Planner{}).Build(profile, disabled)
	if len(plan.Blockers) == 0 {
		t.Fatal("disabled firewall must block Apply")
	}

	extra := healthySnapshot(PlatformLinux)
	extra.Firewall.Scopes = append(extra.Firewall.Scopes, "203.0.113.0/24")
	plan = (Planner{}).Build(profile, extra)
	if plan.NoChanges || len(plan.Blockers) == 0 {
		t.Fatalf("an extra firewall scope must block Apply: %#v", plan)
	}
}

func TestExplicitTargetPlatformMismatchBlocksApply(t *testing.T) {
	profile := DefaultProfile()
	profile.Target.Platform = PlatformWindows
	plan := (Planner{}).Build(profile, healthySnapshot(PlatformLinux))
	if len(plan.Blockers) == 0 || plan.NoChanges {
		t.Fatalf("wrong target platform was not blocked: %#v", plan)
	}
}

func TestLANUsesDetectedUnixScopes(t *testing.T) {
	profile := DefaultProfile()
	profile.Transport.Mode = "lan"
	profile.Exposure.Mode = "lan"
	snapshot := healthySnapshot(PlatformLinux)
	snapshot.Network.LANScopes = []string{"192.168.10.0/24", "fd00:10::/64"}
	snapshot.Firewall = FirewallState{Checked: true, Enabled: true, Provider: "ufw"}
	plan := (Planner{}).Build(profile, snapshot)
	for _, action := range plan.Actions {
		if action.Operation == "configure_firewall" {
			command := strings.Join(action.Command, " ")
			if !strings.Contains(command, "192.168.10.0/24") || !strings.Contains(command, "fd00:10::/64") {
				t.Fatalf("LAN scopes were not all planned: %s", command)
			}
			return
		}
	}
	t.Fatal("LAN firewall action missing")
}

func TestAuthKeyJoinsTailnetButDefersMissingSSHConfiguration(t *testing.T) {
	profile := DefaultProfile()
	profile.Transport.Install = true
	profile.Transport.AuthKey = "tskey-" + "auth-example-once"
	profile.SSH.PublicKeys = []string{"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEB controller"}
	snapshot := healthySnapshot(PlatformWindows)
	snapshot.PackageManager = "winget"
	snapshot.Tailscale = TransportState{}
	snapshot.SSHServer = Capability{}
	snapshot.SSHService = ServiceState{Name: "sshd"}
	snapshot.AuthorizedKeysMatch = false
	snapshot.Firewall = FirewallState{Checked: true, Enabled: true, Provider: "windows-firewall"}

	plan := (Planner{}).Build(profile, snapshot)
	operations := make([]string, 0, len(plan.Actions))
	for _, action := range plan.Actions {
		operations = append(operations, action.Operation)
		if strings.Contains(strings.Join(action.Command, " "), profile.Transport.AuthKey) {
			t.Fatal("Tailscale auth key leaked into the inspectable action plan")
		}
	}
	for _, required := range []string{"install_tailscale", "authenticate_tailscale", "install_ssh"} {
		if !slices.Contains(operations, required) {
			t.Fatalf("one-pass auth-key plan missing %s: %#v", required, operations)
		}
	}
	if len(plan.Blockers) != 0 || slices.Contains(operations, "configure_keys") || slices.Contains(operations, "configure_firewall") {
		t.Fatalf("bootstrap must be executable but defer configuration until fresh evidence: %+v", plan)
	}
}

func TestFirewallScopeNetmaskFormMatchesCIDR(t *testing.T) {
	// Windows reports a rule created with 100.64.0.0/10 back as
	// 100.64.0.0/255.192.0.0; the planner must treat both as converged.
	p := DefaultProfile()
	p.Exposure.Mode = "tailnet"
	s := healthySnapshot(PlatformWindows)
	s.Firewall.Scopes = []string{"100.64.0.0/255.192.0.0 fd7a:115c:a1e0::/48"}
	if got := normalizeFirewallScope("100.64.0.0/255.192.0.0"); got != "100.64.0.0/10" {
		t.Fatalf("netmask scope normalized to %q", got)
	}
	if hasUnexpectedFirewallScopes(s.Firewall, exposureScopes(p, s), false) {
		t.Fatalf("netmask-form scopes should not be flagged as unexpected: %v", exposureScopes(p, s))
	}
	plan := (Planner{}).Build(p, s)
	for _, action := range plan.Actions {
		if action.ID == "configure-firewall" {
			t.Fatalf("expected no firewall action for netmask-form scopes, got %#v", plan.Actions)
		}
	}
}

func TestPlannerRepairsMissingSSHBinary(t *testing.T) {
	p := DefaultProfile()
	s := healthySnapshot(PlatformWindows)
	missing := false
	present := true

	s.SSHServer.BinaryExists = &missing
	plan := (Planner{}).Build(p, s)
	found := false
	for _, action := range plan.Actions {
		if action.ID == "repair-ssh-install" {
			found = true
			if len(action.Command) == 0 {
				t.Fatalf("repair action must carry a Windows command")
			}
		}
		if action.ID == "install-ssh" {
			t.Fatalf("install-ssh must not run when the service is registered; got %#v", plan.Actions)
		}
	}
	if !found {
		t.Fatalf("expected repair-ssh-install action, got %#v", plan.Actions)
	}

	s.SSHServer.BinaryExists = &present
	plan = (Planner{}).Build(p, s)
	for _, action := range plan.Actions {
		if action.ID == "repair-ssh-install" {
			t.Fatalf("repair-ssh-install must not be planned when the binary exists")
		}
	}

	linux := healthySnapshot(PlatformLinux)
	linux.SSHServer.BinaryExists = &missing
	plan = (Planner{}).Build(p, linux)
	for _, action := range plan.Actions {
		if action.ID == "repair-ssh-install" {
			t.Fatalf("repair-ssh-install is Windows-only")
		}
	}
}
