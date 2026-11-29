#requires -Version 5.1
[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [string]$BaseInstaller,
    [Parameter(Mandatory)]
    [string]$UpgradeInstaller,
    [string]$BaseVersion = '0.2.4',
    [string]$UpgradeVersion = '0.2.5'
)

$ErrorActionPreference = 'Stop'
$base = (Resolve-Path -LiteralPath $BaseInstaller).Path
$upgrade = (Resolve-Path -LiteralPath $UpgradeInstaller).Path
$uninstallRoot = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall'
$displayName = 'SSH Launchpad'

function Get-LaunchpadEntries {
    @(Get-ChildItem -LiteralPath $uninstallRoot -ErrorAction SilentlyContinue |
        ForEach-Object { Get-ItemProperty -LiteralPath $_.PSPath } |
        Where-Object DisplayName -EQ $displayName)
}

function Invoke-SilentInstaller([string]$Path) {
    $process = Start-Process -FilePath $Path -ArgumentList '/S' -PassThru -Wait -WindowStyle Hidden
    if ($process.ExitCode -ne 0) {
        throw "Installer failed with exit code $($process.ExitCode): $Path"
    }
}

$existing = Get-LaunchpadEntries
if ($existing.Count -ne 0) {
    throw 'Upgrade smoke requires a clean per-user SSH Launchpad installation state.'
}

$installed = $false
$installDirectory = $null
$sentinel = $null
try {
    Invoke-SilentInstaller $base
    $installed = $true
    $baseEntries = Get-LaunchpadEntries
    if ($baseEntries.Count -ne 1) {
        throw "Expected one v$BaseVersion uninstall entry, found $($baseEntries.Count)."
    }
    if ($baseEntries[0].DisplayVersion -ne $BaseVersion) {
        throw "Expected base DisplayVersion $BaseVersion, got $($baseEntries[0].DisplayVersion)."
    }
    $installDirectory = Split-Path -Parent $baseEntries[0].DisplayIcon
    $sentinel = Join-Path $installDirectory 'upgrade-preservation-sentinel.txt'
    [IO.File]::WriteAllText($sentinel, 'preserve across in-place upgrade')

    Invoke-SilentInstaller $upgrade
    $upgradeEntries = Get-LaunchpadEntries
    if ($upgradeEntries.Count -ne 1) {
        throw "Expected one v$UpgradeVersion uninstall entry, found $($upgradeEntries.Count)."
    }
    if ($upgradeEntries[0].DisplayVersion -ne $UpgradeVersion) {
        throw "Expected upgraded DisplayVersion $UpgradeVersion, got $($upgradeEntries[0].DisplayVersion)."
    }
    $upgradedDirectory = Split-Path -Parent $upgradeEntries[0].DisplayIcon
    if ($upgradedDirectory -ne $installDirectory) {
        throw "Install directory changed during upgrade: '$installDirectory' -> '$upgradedDirectory'."
    }
    if (-not (Test-Path -LiteralPath $sentinel)) {
        throw 'Upgrade removed an unrelated file, indicating uninstall/reinstall instead of in-place replacement.'
    }
    if ($upgradeEntries[0].InstallLocation -ne $installDirectory) {
        throw "InstallLocation was not recorded as '$installDirectory'."
    }

    $programsShortcut = Join-Path ([Environment]::GetFolderPath('Programs')) 'SSH Launchpad.lnk'
    $desktopShortcut = Join-Path ([Environment]::GetFolderPath('Desktop')) 'SSH Launchpad.lnk'
    foreach ($shortcut in @($programsShortcut, $desktopShortcut)) {
        if (-not (Test-Path -LiteralPath $shortcut)) {
            throw "Expected shortcut is missing: $shortcut"
        }
    }

    $executable = $upgradeEntries[0].DisplayIcon
    $productVersion = (Get-Item -LiteralPath $executable).VersionInfo.ProductVersion
    if ($productVersion -notlike "$UpgradeVersion*") {
        throw "Installed executable ProductVersion '$productVersion' does not match '$UpgradeVersion'."
    }

    $marker = Join-Path $installDirectory '.ssh-launchpad-install'
    $savedMarker = "$marker.smoke-backup"
    $scratch = New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString()))
    try {
        $uninstallerCopy = Join-Path $scratch.FullName 'uninstall.exe'
        Copy-Item -LiteralPath ($upgradeEntries[0].UninstallString.Trim('"')) -Destination $uninstallerCopy
        Move-Item -LiteralPath $marker -Destination $savedMarker
        # NSIS _?= disables the respawn, so the PID and exit code are those of
        # the uninstall section. The path must be the final argument and unquoted.
        $process = Start-Process -FilePath $uninstallerCopy -ArgumentList "/S _?=$installDirectory" -PassThru -WindowStyle Hidden
        try {
            if (-not $process.WaitForExit(15000)) {
                $process.Kill()
                $process.WaitForExit()
                throw 'Silent uninstall hung with the install marker missing.'
            }
            if ($process.ExitCode -ne 68) {
                throw "Silent uninstall without marker returned $($process.ExitCode), expected 68."
            }
        }
        finally {
            $process.Dispose()
        }
        foreach ($preserved in @($executable, $sentinel, $programsShortcut, $desktopShortcut, $upgradeEntries[0].PSPath)) {
            if (-not (Test-Path -LiteralPath $preserved)) {
                throw "Refused silent uninstall did not preserve: $preserved"
            }
        }
    }
    finally {
        if (Test-Path -LiteralPath $savedMarker) {
            Move-Item -LiteralPath $savedMarker -Destination $marker
        }
        if ($uninstallerCopy -and (Test-Path -LiteralPath $uninstallerCopy)) {
            Remove-Item -LiteralPath $uninstallerCopy -Force
        }
        Remove-Item -LiteralPath $scratch.FullName -Force
    }

    Write-Host "Installer upgrade smoke passed: $BaseVersion -> $UpgradeVersion in $installDirectory"
}
finally {
    if ($installed) {
        $entry = Get-LaunchpadEntries | Select-Object -First 1
        $uninstaller = if ($entry) { $entry.UninstallString.Trim('"') } else { '' }
        if ($uninstaller -and (Test-Path -LiteralPath $uninstaller)) {
            Invoke-SilentInstaller $uninstaller
        }
        if ($sentinel -and -not (Test-Path -LiteralPath $sentinel)) {
            throw 'Uninstall removed an unrelated sentinel file from the install directory.'
        }
        if ($sentinel -and (Test-Path -LiteralPath $sentinel)) {
            Remove-Item -LiteralPath $sentinel -Force
        }
        if ($installDirectory -and (Test-Path -LiteralPath $installDirectory)) {
            # NSIS spawns a temporary self-deleting copy of uninstall.exe in %TEMP%,
            # so uninstall.exe inside $installDirectory can linger briefly after the
            # parent process exits; without -Recurse PowerShell 7 in non-interactive
            # mode throws a NullReferenceException trying to prompt on a non-empty dir.
            $deadline = (Get-Date).AddSeconds(10)
            while ((Test-Path -LiteralPath $installDirectory) -and @(Get-ChildItem -LiteralPath $installDirectory -Force -ErrorAction SilentlyContinue).Count -gt 0 -and (Get-Date) -lt $deadline) {
                Start-Sleep -Milliseconds 200
            }
            if (Test-Path -LiteralPath $installDirectory) {
                $remaining = @(Get-ChildItem -LiteralPath $installDirectory -Force -ErrorAction SilentlyContinue)
                if ($remaining.Count -eq 0) {
                    Remove-Item -LiteralPath $installDirectory -Force
                } else {
                    $unexpected = @($remaining | Where-Object { $_.Name -ne 'uninstall.exe' })
                    if ($unexpected.Count -gt 0) {
                        throw "Unexpected files remain in install directory after uninstall: $($unexpected.Name -join ', ')"
                    }
                    Remove-Item -LiteralPath $installDirectory -Recurse -Force
                }
            }
        }
    }
    if ((Get-LaunchpadEntries).Count -ne 0) {
        throw 'Upgrade smoke cleanup failed: uninstall entry remains.'
    }
}
