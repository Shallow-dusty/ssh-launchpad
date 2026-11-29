package launchpad

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
)

func TestGeneratedWindowsPowerShellParses(t *testing.T) {
	parser := "powershell.exe" // The native Windows runner checks Windows PowerShell 5.1.
	if runtime.GOOS != "windows" {
		parser = "pwsh"
		if _, err := exec.LookPath(parser); err != nil {
			t.Skip("optional PowerShell parser missing; Windows CI runs the required 5.1 parser")
		}
	}
	actions := generatedSyntaxTestActions(t, PlatformWindows)
	profile := DefaultProfile()
	profile.Transport.AuthKey = "tskey-auth-example''quoted"
	materialized, err := materializeActionCommand(authenticateTailscaleAction(Snapshot{Platform: PlatformWindows}), profile, PlatformWindows)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := healthySnapshot(PlatformWindows)
	snapshot.TargetUser, snapshot.TargetUserIsAdmin, snapshot.windowsStockAdminMatch = "示例用户", true, true
	snapshot.SSHServer.Path, snapshot.SSHService.ConfigPath = fixtureSSHD, fixtureWindowsConfig
	snapshot.SSHService.PathName = `"` + fixtureSSHD + `"`
	actions = append(actions,
		Action{ID: "authenticate-tailscale-materialized", Command: materialized},
		configureSSHAction(profile, snapshot),
		Action{ID: "ssh-service-inventory", Command: psCommand(windowsSSHServiceQuery)},
		Action{ID: "strict-firewall-inventory", Command: psCommand(windowsFirewallProbeScript(22, true))},
		Action{ID: "scoped-firewall-probe", Command: psCommand(windowsFirewallProbeScript(22, false))},
		Action{ID: "scoped-firewall-inventory", Command: psCommand(windowsFirewallInventoryScript(22))},
		Action{ID: "msi-signature", Command: msiSignatureCommand(`C:\fixtures\package.msi`, msiPublisherTailscale)},
	)
	for _, action := range actions {
		for _, command := range [][]string{action.Command, action.RollbackCommand} {
			script, ok := powerShellScript(command)
			if !ok {
				continue
			}
			cmd := exec.Command(
				parser,
				"-NoProfile",
				"-NonInteractive",
				"-Command",
				`[void][scriptblock]::Create($env:SSH_LAUNCHPAD_SCRIPT)`,
			)
			cmd.Env = append(os.Environ(), "SSH_LAUNCHPAD_SCRIPT="+script)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s PowerShell syntax failed: %v\n%s", action.ID, err, output)
			}
		}
	}
}

func powerShellScript(command []string) (string, bool) {
	if len(command) < 2 || !strings.Contains(strings.ToLower(command[0]), "powershell") {
		return "", false
	}
	for index, argument := range command {
		if strings.EqualFold(argument, "-Command") && index+1 < len(command) {
			return command[index+1], true
		}
	}
	return "", false
}
