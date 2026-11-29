package launchpad

import (
	"fmt"
	"strings"
)

func enableSSHAction(profile Profile, snapshot Snapshot) Action {
	a := baseAction("enable-sshd", "enable_sshd", "ssh-service", RiskMedium, "Enable and start the SSH service", "The SSH service is missing from the desired running state.")
	a.RequiresElevation = true
	a.Reversible = true
	switch snapshot.Platform {
	case PlatformWindows:
		prelude := "$ErrorActionPreference='Stop'; " + windowsSSHBindingGuard(snapshot.SSHService)
		prepare := "$p=" + powershellLiteral(configuredSSHPolicyPath(snapshot)) + "; $sshd=" + windowsSSHExecutableLiteral(snapshot) + "; "
		a.Command = psCommand(prelude + prepare + windowsHostKeyBootstrap +
			`& $sshd -t -f $p; if($LASTEXITCODE -ne 0){throw 'sshd_config validation failed before enabling sshd'}; Set-Service sshd -StartupType Automatic; if((Get-Service sshd).Status -ne 'Running'){Start-Service sshd}`)
		policy := snapshot.SSHService.StartPolicy
		if strings.EqualFold(policy, "auto") || strings.EqualFold(policy, "automatic") {
			policy = "Automatic"
		} else if strings.EqualFold(policy, "disabled") {
			policy = "Disabled"
		} else {
			policy = "Manual"
		}
		verb := "Stop-Service"
		if snapshot.SSHService.Running {
			verb = "Start-Service"
		}
		a.RollbackCommand = psCommand(prelude + fmt.Sprintf("Set-Service sshd -StartupType Manual; %s sshd; Set-Service sshd -StartupType %s", verb, policy))
	case PlatformMacOS:
		a.Command = []string{"systemsetup", "-setremotelogin", "on"}
		a.RollbackCommand = []string{"systemsetup", "-setremotelogin", map[bool]string{true: "on", false: "off"}[snapshot.SSHService.Running]}
	default:
		service := serviceName(profile, snapshot)
		a.Command = []string{"systemctl", "enable", "--now", service}
		startup := "disable"
		if snapshot.SSHService.StartPolicy == "enabled" {
			startup = "enable"
		}
		state := "stop"
		if snapshot.SSHService.Running {
			state = "start"
		}
		a.RollbackCommand = unixCommand(fmt.Sprintf("set -eu; systemctl %s %s; systemctl %s %s", startup, shQuote(service), state, shQuote(service)))
	}
	return a
}

func serviceName(profile Profile, snapshot Snapshot) string {
	if profile.Advanced.LinuxSSHService != "" && profile.Advanced.LinuxSSHService != "auto" {
		return profile.Advanced.LinuxSSHService
	}
	if snapshot.SSHService.Name != "" && snapshot.SSHService.Name != "auto" {
		return snapshot.SSHService.Name
	}
	return "sshd"
}
