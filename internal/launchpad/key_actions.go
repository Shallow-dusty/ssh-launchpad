package launchpad

import (
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
)

func keyCommands(profile Profile, snapshot Snapshot) ([]string, []string) {
	keys := profile.SSH.PublicKeys
	if profile.sessionID != "" {
		keys = make([]string, 0, len(profile.SSH.PublicKeys))
		for _, value := range profile.SSH.PublicKeys {
			if key, err := parseControllerPublicKey(value); err == nil {
				raw := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
				keys = append(keys, raw+" "+keyMarker(profile.sessionID))
			}
		}
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(strings.Join(keys, "\n") + "\n"))
	suffix := ".ssh-launchpad-" + backupStamp() + ".bak"
	if snapshot.Platform == PlatformWindows {
		path := windowsProjectedKeyPath(snapshot)
		b := path + suffix
		prelude := "$ErrorActionPreference='Stop'; $p=" + powershellLiteral(path) + "; $b=" + powershellLiteral(b) + "; $dir=Split-Path -Parent $p; "
		// Bind per-user ACLs to the initiating token, not to whoever entered
		// administrator credentials at the UAC prompt.
		owner := "[Security.Principal.WindowsIdentity]::GetCurrent().User.Value"
		if snapshot.windowsTarget != nil {
			owner = powershellLiteral(snapshot.windowsTarget.SID)
		}
		if windowsSharedKeyFile(snapshot) {
			owner = "'S-1-5-32-544'"
		}
		prelude += `foreach($f in @((Split-Path -Parent $dir),$dir,$p,$b,($b+'.ready'),($b+'.acl'),($b+'.tmp'))){if((Test-Path -LiteralPath $f) -and ((Get-Item -LiteralPath $f -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)){throw 'Key and backup paths must not be reparse points'}}; `
		apply := prelude + fmt.Sprintf(`if((Test-Path -LiteralPath $b) -or (Test-Path -LiteralPath ($b+'.ready')) -or (Test-Path -LiteralPath ($b+'.acl')) -or (Test-Path -LiteralPath ($b+'.tmp'))){throw 'Key backup exists'}; if(!(Test-Path -LiteralPath $dir)){New-Item -ItemType Directory -Path $dir | Out-Null}; $had=Test-Path -LiteralPath $p; if($had){Get-Acl -LiteralPath $p | Export-Clixml -LiteralPath ($b+'.acl'); Copy-Item -LiteralPath $p -Destination ($b+'.tmp'); Move-Item -LiteralPath ($b+'.tmp') -Destination $b}; [IO.File]::WriteAllText(($b+'.ready'),[string]$had); $existing=[object[]]@(if($had){[IO.File]::ReadAllLines($p)}); $wanted=[object[]]@([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('%s')) -split '\r?\n' | Where-Object {$_}); $merged=[object[]]@($existing+$wanted | Select-Object -Unique); [IO.File]::WriteAllLines($p,[string[]]$merged,[Text.UTF8Encoding]::new($false)); $owner=%s; $acl=[Security.AccessControl.FileSecurity]::new(); $acl.SetAccessRuleProtection($true,$false); foreach($id in (@('S-1-5-18','S-1-5-32-544',$owner) | Select-Object -Unique)){ $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new([Security.Principal.SecurityIdentifier]::new($id),'FullControl','Allow')) }; $acl.SetOwner([Security.Principal.SecurityIdentifier]::new($owner)); Set-Acl -LiteralPath $p -AclObject $acl`, encoded, owner)
		rollback := prelude + `if(Test-Path -LiteralPath ($b+'.ready')){if((Get-Content -LiteralPath ($b+'.ready') -Raw) -eq 'True'){if(!(Test-Path -LiteralPath $b)){throw 'Original key backup is missing'}; Copy-Item -LiteralPath $b -Destination $p -Force; Set-Acl -LiteralPath $p -AclObject (Import-Clixml -LiteralPath ($b+'.acl'))}else{if(Test-Path -LiteralPath $p){Remove-Item -LiteralPath $p -Force}}}; foreach($f in @($b,($b+'.ready'),($b+'.acl'),($b+'.tmp'))){ if(Test-Path -LiteralPath $f){ Remove-Item -LiteralPath $f -Force -ErrorAction Stop } }`
		return psCommand(apply), psCommand(rollback)
	}
	target := `target_user="${SUDO_USER:-$(id -un)}"; if command -v getent >/dev/null 2>&1; then target_home="$(getent passwd "$target_user" | cut -d: -f6)"; elif command -v dscacheutil >/dev/null 2>&1; then target_home="$(dscacheutil -q user -a name "$target_user" | awk '/^dir:/{print $2; exit}')"; else target_home="$HOME"; fi; [ -n "$target_home" ]; `
	prelude := `set -eu; ` + target + `ssh_dir="$target_home/.ssh"; path="$ssh_dir/authorized_keys"; backup="$path` + suffix + `"; if [ -L "$ssh_dir" ] || [ -L "$path" ] || [ -L "$backup" ] || [ -L "$backup.created" ]; then echo 'key paths must not be symlinks' >&2; exit 1; fi; `
	decode := "-d"
	if snapshot.Platform == PlatformMacOS {
		decode = "-D"
	}
	apply := prelude + `if [ "$(id -u)" -eq 0 ]; then target_uid=$(id -u "$target_user"); target_gid=$(id -g "$target_user"); fi; if [ -e "$ssh_dir" ] && [ ! -d "$ssh_dir" ]; then exit 1; fi; if [ ! -d "$ssh_dir" ]; then mkdir -m 700 "$ssh_dir"; if [ "$(id -u)" -eq 0 ]; then chown "$target_uid:$target_gid" "$ssh_dir"; fi; fi; if [ -e "$path" ] && [ ! -f "$path" ]; then exit 1; fi; if [ -e "$backup" ] || [ -e "$backup.created" ] || [ -e "$backup.tmp" ] || [ -L "$backup.tmp" ]; then echo 'key backup already exists' >&2; exit 1; fi; if [ -f "$path" ]; then cp -p "$path" "$backup.tmp"; mv "$backup.tmp" "$backup"; else (set -C; : > "$backup.created"); fi; tmp="$(mktemp "$ssh_dir/.ssh-launchpad.tmp.XXXXXX")"; trap 'rm -f "$tmp"' EXIT HUP INT TERM; if [ -f "$path" ]; then cat "$path" > "$tmp"; fi; printf '\n' >> "$tmp"; printf %s ` + shQuote(encoded) + ` | base64 ` + decode + ` >> "$tmp"; chmod 600 "$tmp"; if [ "$(id -u)" -eq 0 ]; then chown "$target_uid:$target_gid" "$tmp"; fi; mv "$tmp" "$path"`
	rollback := prelude + `if [ -e "$path" ] && [ ! -f "$path" ]; then exit 1; fi; if [ -f "$backup" ]; then cp -p "$backup" "$path"; elif [ -f "$backup.created" ]; then rm -f "$path"; fi; rm -f "$backup" "$backup.created" "$backup.ready" "$backup.tmp"`
	return unixCommand(apply), unixCommand(rollback)
}

func configureKeysAction(profile Profile, snapshot Snapshot) Action {
	a := baseAction("configure-authorized-keys", "configure_keys", "authentication", RiskHigh, "Merge the declared SSH public keys", "One or more declared controller public keys are not present. Existing keys are preserved and the file is backed up.")
	a.RequiresElevation = snapshot.Platform == PlatformWindows && windowsSharedKeyFile(snapshot)
	a.Reversible = true
	a.Command, a.RollbackCommand = keyCommands(profile, snapshot)
	a.Params = map[string]string{"keyCount": strconv.Itoa(len(profile.SSH.PublicKeys))}
	if profile.sessionID != "" {
		a.RequiresElevation = true
		path, _ := authorizedKeysPath(snapshot)
		if snapshot.Platform == PlatformWindows {
			path = windowsProjectedKeyPath(snapshot)
		}
		if filepath.IsAbs(path) {
			a.Params["authorizedKeysPath"] = path
		}
		a.Params["publicKeyMarker"] = keyMarker(profile.sessionID)
	}
	return a
}
