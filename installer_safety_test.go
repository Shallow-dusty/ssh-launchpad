package main

import (
	"os"
	"strings"
	"testing"

	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

func TestWindowsInstallerMissingMarkerIsSilentAndFailClosed(t *testing.T) {
	data, err := os.ReadFile("packaging/windows/installer/project.nsi")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(data), `Section "uninstall"`)
	if !ok {
		t.Fatal("uninstall section is missing")
	}
	var lines []string
	for line := range strings.SplitSeq(section, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, ";") {
			lines = append(lines, line)
		}
	}
	if len(lines) < 6 || lines[1] != `IfFileExists "$INSTDIR\.ssh-launchpad-install" +4 0` ||
		!strings.HasPrefix(lines[2], "MessageBox MB_OK|") || !strings.HasSuffix(lines[2], " /SD IDOK") ||
		lines[3] != "SetErrorLevel 68" || lines[4] != "Abort" || !strings.HasPrefix(lines[5], "Delete ") {
		t.Fatal("marker check must silently return 68 before deleting anything")
	}
}

func TestPortableMacOSExamplePlansWithoutFirewallOrTailnet(t *testing.T) {
	profile, err := launchpad.LoadProfile("profiles/macos-example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if profile.Target.Platform != launchpad.PlatformMacOS || !profile.SSH.Enabled || profile.SSH.Port != 22 ||
		profile.SSH.PasswordAuthentication || len(profile.SSH.PublicKeys) != 1 ||
		profile.Transport.Mode != "lan" || profile.Transport.Install || profile.Exposure.Mode != "lan" ||
		profile.Exposure.FirewallPolicy != launchpad.FirewallNone {
		t.Fatal("macOS example must explicitly select LAN, port 22, key-only auth and no firewall mutations")
	}
	plan := (launchpad.Planner{}).Build(profile, launchpad.Snapshot{
		Platform:                 launchpad.PlatformMacOS,
		SSHClient:                launchpad.Capability{Installed: true},
		SSHServer:                launchpad.Capability{Installed: true},
		SSHService:               launchpad.ServiceState{Running: true},
		SSHPort:                  22,
		SSHConfigValid:           true,
		SSHAuthenticationChecked: true,
		SSHPubkeyAuthentication:  true,
		AuthorizedKeysChecked:    true,
		AuthorizedKeysMatch:      true,
	})
	if !plan.NoChanges {
		t.Fatalf("expected no changes on a matching macOS fixture: blockers=%v actions=%v", plan.Blockers, plan.Actions)
	}
}

func TestWindowsInstallerCannotRecursivelyDeleteInstallDirectory(t *testing.T) {
	data, err := os.ReadFile("packaging/windows/installer/project.nsi")
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	for _, forbidden := range []string{
		"MUI_PAGE_DIRECTORY",
		"RMDir /r $INSTDIR",
		`RMDir /r "$INSTDIR"`,
	} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("installer retains unsafe custom-directory deletion: %s", forbidden)
		}
	}
	for _, required := range []string{
		`Delete "$INSTDIR\${PRODUCT_EXECUTABLE}"`,
		`Delete "$INSTDIR\.ssh-launchpad-install"`,
		`RMDir "$INSTDIR"`,
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("installer is missing bounded uninstall step: %s", required)
		}
	}
}
