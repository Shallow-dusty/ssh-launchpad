package launchpad

import (
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strconv"
)

// windowsHostKeyBootstrap generates the SSH host identity when it is missing.
// A fresh capability install ships neither sshd_config nor host keys, and
// `sshd -t` refuses to validate a config without a usable host key
// ("no hostkeys available"). The Win32-OpenSSH port only accepts a host key
// whose private file is restricted to SYSTEM/Administrators *and* owned by
// SYSTEM, so a user-context generation must fix both the ACL and the owner.
const windowsHostKeyBootstrap = `$hd=Split-Path -Parent $p; if(-not (Test-Path -LiteralPath (Join-Path $hd 'ssh_host_ed25519_key'))){ & (Join-Path (Split-Path -Parent $sshd) 'ssh-keygen.exe') -A | Out-Null; if($LASTEXITCODE -ne 0){throw 'Failed to generate SSH host keys'}; foreach($hk in Get-ChildItem -Path (Join-Path $hd 'ssh_host_*_key')){ $acl=New-Object System.Security.AccessControl.FileSecurity; $acl.SetAccessRuleProtection($true,$false); $acl.AddAccessRule((New-Object System.Security.AccessControl.FileSystemAccessRule('NT AUTHORITY\SYSTEM','FullControl','Allow'))); $acl.AddAccessRule((New-Object System.Security.AccessControl.FileSystemAccessRule('BUILTIN\Administrators','FullControl','Allow'))); Set-Acl -LiteralPath $hk.FullName -AclObject $acl; & icacls.exe $hk.FullName /setowner '*S-1-5-18' | Out-Null; if($LASTEXITCODE -ne 0){throw 'Failed to set SSH host key owner'} } }; `

func configCommands(profile Profile, snapshot Snapshot) ([]string, []string) {
	path := configuredSSHPolicyPath(snapshot)
	if snapshot.Platform == PlatformMacOS {
		return macOSDropInCommands(path, profile, "/usr/sbin/sshd")
	}
	backup := path + ".ssh-launchpad-" + backupStamp() + ".bak"
	block := fmt.Sprintf("# BEGIN SSH-LAUNCHPAD\nPort %d\nPubkeyAuthentication yes\nPasswordAuthentication %s\nKbdInteractiveAuthentication no\nChallengeResponseAuthentication no\n# END SSH-LAUNCHPAD\n", profile.SSH.Port, yesNo(profile.SSH.PasswordAuthentication))
	encoded := base64.StdEncoding.EncodeToString([]byte(block))
	if snapshot.Platform == PlatformWindows {
		return windowsConfigCommands(profile, snapshot, path, backup, encoded)
	}
	prelude := fmt.Sprintf(`set -eu; path=%s; backup=%s; `, shQuote(path), shQuote(backup))
	decode := "-d"
	validate := "sshd -t"
	restart := "systemctl restart " + shQuote(serviceName(profile, snapshot))
	apply := prelude + `if [ -L "$path" ] || [ ! -f "$path" ] || [ -e "$backup" ] || [ -L "$backup" ] || [ -e "$backup.tmp" ] || [ -L "$backup.tmp" ]; then echo 'unsupported config or existing backup' >&2; exit 1; fi; cp -p "$path" "$backup.tmp"; mv "$backup.tmp" "$backup"; tmp="$(mktemp)"; trap 'rm -f "$tmp"' EXIT HUP INT TERM; printf %s ` + shQuote(encoded) + ` | base64 ` + decode + ` > "$tmp"; awk 'BEGIN{managed=0} /^# BEGIN SSH-LAUNCHPAD$/{managed=1;next} /^# END SSH-LAUNCHPAD$/{managed=0;next} tolower($1) ~ /^port(=|$)/{next} !managed{print}' "$path" >> "$tmp"; cat "$tmp" > "$path"; ` + validate
	rollback := prelude + `if [ -L "$path" ] || [ -L "$backup" ]; then exit 1; fi; if [ -f "$backup" ]; then cp -p "$backup" "$path"; `
	if snapshot.SSHService.Running {
		apply += "; " + restart
		rollback += restart + "; "
	}
	rollback += `rm -f "$backup" "$backup.tmp"; fi`
	return unixCommand(apply), unixCommand(rollback)
}

func configureSSHAction(profile Profile, snapshot Snapshot) Action {
	a := baseAction("configure-sshd", "configure_sshd", "ssh-config", RiskHigh, fmt.Sprintf("Set SSH port %d and key-oriented authentication", profile.SSH.Port), "The effective SSH port, configuration validity, or authentication policy does not match the profile.")
	a.RequiresElevation = true
	a.Reversible = true
	a.Command, a.RollbackCommand = configCommands(profile, snapshot)
	a.Params = map[string]string{"port": strconv.Itoa(profile.SSH.Port), "managedBlock": "SSH-LAUNCHPAD", "configPath": configuredSSHPolicyPath(snapshot)}
	if snapshot.Platform == PlatformMacOS {
		a.Params["dropInPath"] = filepath.Join(filepath.Dir(configuredSSHPolicyPath(snapshot)), "sshd_config.d", macDropInName)
		a.Summary = "Manage key-oriented authentication in the macOS SSH drop-in"
	}
	return a
}
