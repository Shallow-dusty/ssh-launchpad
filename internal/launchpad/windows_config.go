package launchpad

import (
	"encoding/base64"
	"path/filepath"
	"strings"
)

func windowsTargetMatchBlock(profile Profile, snapshot Snapshot) string {
	if profile.SSH.AdminAccessMode == AdminShared || !snapshot.TargetUserIsAdmin || !snapshot.windowsStockAdminMatch ||
		!validWindowsMatchUser(snapshot.TargetUser) {
		return ""
	}
	return windowsTargetMatchBegin + "\nMatch User \"" + windowsMatchUser(snapshot.TargetUser) +
		"\"\n    AuthorizedKeysFile .ssh/authorized_keys\n" + windowsTargetMatchEnd + "\n"
}

// The service guard and -t refer to the exact registered executable/config set
// from Check, whether it is the Windows Capability or the official MSI.
func windowsConfigCommands(profile Profile, snapshot Snapshot, config, backup, encoded string) ([]string, []string) {
	prelude := "$ErrorActionPreference='Stop'; $p=" + powershellLiteral(config) + "; $b=" + powershellLiteral(backup) +
		"; $sshd=" + windowsSSHExecutableLiteral(snapshot) + "; " + windowsSSHBindingGuard(snapshot.SSHService)
	apply := prelude + `$utf8=[Text.UTF8Encoding]::new($false); if((Test-Path $b) -or (Test-Path ($b+'.created')) -or (Test-Path ($b+'.tmp'))){throw 'SSH config backup already exists'}; $had=Test-Path -LiteralPath $p; if($had){Copy-Item -LiteralPath $p -Destination ($b+'.tmp'); Move-Item -LiteralPath ($b+'.tmp') -Destination $b; $raw=Get-Content -LiteralPath $p -Raw -Encoding UTF8}else{$dir=Split-Path -Parent $p; if(-not (Test-Path -LiteralPath $dir)){New-Item -ItemType Directory -Force -Path $dir | Out-Null}; $raw=Get-Content -LiteralPath (Join-Path (Split-Path -Parent $sshd) 'sshd_config_default') -Raw -Encoding UTF8; [IO.File]::WriteAllText(($b+'.created'),'created')}; $raw=[regex]::Replace($raw,'(?ms)^# BEGIN SSH-LAUNCHPAD\r?\n.*?^# END SSH-LAUNCHPAD\r?\n?',''); $raw=[regex]::Replace($raw,'(?ms)^# BEGIN SSH-LAUNCHPAD TARGET\r?\n.*?^# END SSH-LAUNCHPAD TARGET\r?\n?',''); $raw=[regex]::Replace($raw,'(?im)^[\t ]*Port(?:\s+|=)[^\r\n]*\r?\n?',''); `
	if targetMatch := windowsTargetMatchBlock(profile, snapshot); targetMatch != "" {
		target := base64.StdEncoding.EncodeToString([]byte(targetMatch))
		apply += `$match=[regex]::Matches($raw,'(?im)^[\t ]*Match[\t ]+Group[\t ]+administrators[\t ]*(?:#[^\r\n]*)?\r?$'); if($match.Count -ne 1){throw 'Expected one stock Windows Administrators Match block'}; $raw=$raw.Insert($match[0].Index,[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('` + target + `'))); `
	}
	apply += `$block=[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('` + encoded + `')); [IO.File]::WriteAllText($p,($block+$raw.TrimStart()),$utf8); ` +
		windowsHostKeyBootstrap + `& $sshd -t -f $p; if($LASTEXITCODE -ne 0){throw 'sshd_config validation failed'}; `
	rollback := prelude + `$restored=$false; if(Test-Path -LiteralPath $b){Copy-Item -LiteralPath $b -Destination $p -Force; $restored=$true}elseif(Test-Path -LiteralPath ($b+'.created')){if(Test-Path -LiteralPath $p){Remove-Item -LiteralPath $p -Force}}; `
	if snapshot.SSHService.Running {
		apply += `Restart-Service sshd -ErrorAction Stop; `
		rollback += `if($restored){& $sshd -t -f $p; if($LASTEXITCODE -ne 0){throw 'Restored sshd config did not validate'}; Restart-Service sshd -ErrorAction Stop}; `
	}
	rollback += `foreach($f in @($b,($b+'.created'),($b+'.tmp'))){ if(Test-Path -LiteralPath $f){ Remove-Item -LiteralPath $f -Force -ErrorAction Stop } }; `
	return psCommand(apply), psCommand(rollback)
}

func windowsSSHExecutableLiteral(snapshot Snapshot) string {
	if snapshot.SSHServer.Path != "" {
		return powershellLiteral(snapshot.SSHServer.Path)
	}
	return `"$env:WINDIR\System32\OpenSSH\sshd.exe"`
}

func configuredSSHPolicyPath(snapshot Snapshot) string {
	if snapshot.Platform == PlatformWindows && snapshot.SSHService.ConfigPath != "" {
		return snapshot.SSHService.ConfigPath
	}
	return sshConfigPath(snapshot.Platform)
}

func windowsProjectedKeyPath(snapshot Snapshot) string {
	if snapshot.SSHAuthorizedKeysFile != "" {
		return snapshot.SSHAuthorizedKeysFile
	}
	if snapshot.windowsTarget != nil {
		return filepath.Join(snapshot.windowsTarget.Home, ".ssh", "authorized_keys")
	}
	path, _ := authorizedKeysPath(snapshot)
	return path
}

func windowsSharedKeyFile(snapshot Snapshot) bool {
	return strings.EqualFold(filepath.Base(windowsProjectedKeyPath(snapshot)), "administrators_authorized_keys")
}
