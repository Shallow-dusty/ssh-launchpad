package launchpad

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/components"
)

// repairSSHInstallAction restores a Windows OpenSSH Server installation whose
// sshd executable has gone missing (typically quarantined by antivirus)
// while the service registration and the Windows capability state still
// report installed. It removes and re-adds the Windows capability. When the
// server was installed outside Windows capabilities, the command fails with
// actionable guidance instead of guessing.
func repairSSHInstallAction(profile Profile, snapshot Snapshot) Action {
	a := baseAction("repair-ssh-install", "repair_ssh_install", "ssh-packages", RiskMedium, "Reinstall the OpenSSH Server capability whose sshd.exe is missing", "The sshd service is registered but its executable is gone, usually because antivirus software quarantined it.")
	a.RequiresElevation = true
	a.Reversible = false
	if snapshot.Platform != PlatformWindows {
		a.Command = nil
		return a
	}
	if !isWindowsCapabilityPath(snapshot.SSHServer.Path) {
		a.Summary = "Repair the registered Win32-OpenSSH installation using a pinned official MSI"
		return pinnedComponentAction(a, components.OpenSSH, snapshot, "ADDLOCAL=Client,Server", "REINSTALL=ALL", "REINSTALLMODE=vomus")
	}
	if profile.Download.OpenSSHProvider == components.MSIOfficial {
		a.Reason = "The registered broken service belongs to Windows Capability. Repair it with windows-capability first; an MSI will not replace that service in-place."
		return a
	}
	a.Command = psCommand("$ErrorActionPreference='Stop'; " + windowsSSHBindingGuard(snapshot.SSHService) + `$n='OpenSSH.Server~~~~0.0.1.0'; $c=Get-WindowsCapability -Online -Name $n -ErrorAction Stop; if($c.State -ne 'Installed'){throw 'sshd.exe is missing but OpenSSH Server is not a Windows capability; use its verified original installer instead'}; Stop-Service sshd -Force -ErrorAction SilentlyContinue; Write-Progress -Activity 'OpenSSH Server repair' -Status 'Removing broken capability'; Remove-WindowsCapability -Online -Name $n | Out-Null; Write-Progress -Activity 'OpenSSH Server repair' -Status 'Reinstalling'; Add-WindowsCapability -Online -Name $n | Out-Null`)
	return a
}

func installSSHAction(profile Profile, snapshot Snapshot) Action {
	a := baseAction("install-ssh", "install_ssh", "ssh-packages", RiskMedium, "Install the OpenSSH client and server", "One or both OpenSSH capabilities are missing.")
	a.RequiresElevation = true
	a.Reversible = false
	if !supportedPackageStrategy(profile.Download.Strategy) {
		a.Reason = "OpenSSH installation supports a trusted system provider or the pinned official Windows MSI. Use --offline-dir with a catalog asset. No unverified fallback will be attempted."
		return a
	}
	switch snapshot.Platform {
	case PlatformWindows:
		if profile.Download.OpenSSHProvider == components.MSIOfficial ||
			(profile.Download.OpenSSHProvider == "" && profile.Download.OfflineDir != "" && !snapshot.SSHServer.Installed) {
			if snapshot.SSHServer.Installed && isWindowsCapabilityPath(snapshot.SSHServer.Path) {
				a.Reason = "A Windows Capability sshd is already registered. Choose windows-capability instead of layering an MSI over it."
				return a
			}
			return pinnedComponentAction(a, components.OpenSSH, snapshot, "ADDLOCAL=Client,Server")
		}
		a.Command = psCommand(`$ErrorActionPreference='Stop'; foreach($n in 'OpenSSH.Client~~~~0.0.1.0','OpenSSH.Server~~~~0.0.1.0'){ $c=Get-WindowsCapability -Online -Name $n; if($c.State -ne 'Installed'){ Write-Progress -Activity 'Windows OpenSSH servicing' -Status $n; Add-WindowsCapability -Online -Name $n | Out-Host } }`)
	case PlatformMacOS:
		a.Mutating = false
		a.Risk = RiskLow
		a.Summary = "Use the OpenSSH components included with macOS"
		a.Reason = "Restore the built-in macOS OpenSSH components before continuing."
		a.Command = nil
	case PlatformLinux, PlatformWSL:
		if command := linuxInstallSSH(snapshot.PackageManager); command != "" {
			a.Command = unixCommand(command)
		} else {
			a.Reason = "No supported native Linux package manager was found. Install the OpenSSH client and server with your distribution's trusted provider, then run Check again."
		}
	default:
		a.Command = nil
	}
	return a
}

// authenticateTailscaleAction joins the tailnet with the profile's auth key.
// The step is deliberately irreversible: leaving a tailnet is an account-level
// decision, and rollback of a partially applied plan still covers every SSH
// and firewall change that follows. Joining a tailnet on its own does not
// expose SSH.
func authenticateTailscaleAction(snapshot Snapshot) Action {
	a := baseAction("authenticate-tailscale", "authenticate_tailscale", "transport", RiskMedium, "Join the configured Tailscale network with the profile auth key", "The profile supplies a Tailscale auth key and this device is not online.")
	a.RequiresElevation = snapshot.Platform != PlatformMacOS
	a.Reversible = false
	a.Command = []string{tailscaleAuthCommandMarker}
	return a
}

func installTailscaleAction(profile Profile, snapshot Snapshot) Action {
	a := baseAction("install-tailscale", "install_tailscale", "transport", RiskMedium, "Install Tailscale as the optional secure transport", "Tailnet mode is requested and Tailscale is missing.")
	a.RequiresElevation = true
	a.Reversible = false
	if !supportedPackageStrategy(profile.Download.Strategy) && !(profile.Download.Strategy == "offline" && snapshot.Platform == PlatformWindows) {
		a.Reason = "The Tailscale installer does not support this download strategy. Choose the pinned official package, a trusted package manager or a verified Windows offline installer."
		return a
	}
	switch snapshot.Platform {
	case PlatformWindows:
		if profile.Download.Strategy == "offline" {
			a.Command = []string{profile.Download.OfflineBundle, "/quiet"}
			a.Params = map[string]string{
				"artifactPath":   profile.Download.OfflineBundle,
				"artifactSHA256": profile.Download.OfflineSHA256,
			}
			if strings.EqualFold(filepath.Ext(profile.Download.OfflineBundle), ".msi") {
				a.Command = []string{profile.Download.OfflineBundle}
				a.Params["msiPublisher"] = msiPublisherTailscale
			}
		} else if profile.Download.Strategy == "package-manager" && snapshot.PackageManager == "winget" {
			a.Command = []string{"winget.exe", "install", "--id", "Tailscale.Tailscale", "--exact", "--accept-package-agreements", "--accept-source-agreements"}
		} else if profile.Download.Strategy == "official" {
			return pinnedComponentAction(a, components.Tailscale, snapshot)
		} else {
			a.Reason = "Tailscale package-manager strategy needs winget. The official strategy uses a pinned MSI."
		}
	case PlatformMacOS:
		if profile.Download.Strategy == "official" {
			return pinnedComponentAction(a, components.Tailscale, snapshot)
		}
		// Homebrew does not support installing a cask as the root helper.
		a.Reason = "Use the pinned official macOS PKG or install the Homebrew cask as your normal user before Check."
	case PlatformLinux, PlatformWSL:
		switch {
		case profile.Download.Strategy == "package-manager" && snapshot.tailscalePackageAvailable &&
			(snapshot.PackageManager == "apt-get" || snapshot.PackageManager == "dnf" || snapshot.PackageManager == "yum"):
			a.Command = []string{snapshot.PackageManager, "install", "-y", "tailscale"}
		case profile.Download.Strategy == "package-manager" && snapshot.PackageManager == "apt-get":
			a.Reason = "No Tailscale candidate was found in local APT metadata. Configure the trusted repository for your distribution and refresh its metadata, or install Tailscale manually. " + linuxTailscalePrerequisite
		default:
			a.Reason = linuxTailscalePrerequisite
		}
	}
	return a
}

const linuxTailscalePrerequisite = "Install Tailscale from a trusted signed repository or verified offline package and make sure tailscaled is running. See https://tailscale.com/kb/1031/install-linux, then run Check again. SSH Launchpad does not add repositories or run remote installation scripts."

func probeAPTTailscalePackage(ctx context.Context, run func(context.Context, time.Duration, string, ...string) ([]byte, error)) bool {
	// Use existing metadata only. Disabling the disk caches prevents apt-cache
	// from creating or refreshing binary cache files during Check/Plan.
	out, err := run(ctx, 5*time.Second, "apt-cache", "-o", "Dir::Cache::pkgcache=", "-o", "Dir::Cache::srcpkgcache=", "--no-all-versions", "show", "tailscale")
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		if line == "Package: tailscale" {
			return true
		}
	}
	return false
}

// Query only existing RPM metadata. Isolate the package manager's logs and
// persistent bookkeeping; Check never refreshes repositories or enables one.
func probeRPMTailscalePackage(ctx context.Context, manager string, run func(context.Context, time.Duration, string, ...string) ([]byte, error)) bool {
	if manager != "dnf" && manager != "yum" {
		return false
	}
	dir, err := os.MkdirTemp("", "ssh-launchpad-rpm-check-*")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	out, err := run(ctx, 8*time.Second, manager, "--cacheonly", "--noplugins", "--setopt=logdir="+dir, "--setopt=logfile="+filepath.Join(dir, "yum.log"), "--setopt=persistdir="+dir, "-q", "list", "--available", "tailscale")
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && strings.HasPrefix(fields[0], "tailscale.") {
			return true
		}
	}
	return false
}

func supportedPackageStrategy(strategy string) bool {
	return strategy == "official" || strategy == "package-manager"
}

func isWindowsCapabilityPath(path string) bool {
	return path == "" || strings.HasSuffix(strings.ToLower(strings.ReplaceAll(path, "/", "\\")), `\system32\openssh\sshd.exe`)
}

func linuxInstallSSH(manager string) string {
	switch manager {
	case "apt-get":
		return "apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y openssh-client openssh-server"
	case "dnf":
		return "dnf install -y openssh-clients openssh-server"
	case "yum":
		return "yum install -y openssh-clients openssh-server"
	case "zypper":
		return "zypper --non-interactive install openssh"
	case "pacman":
		return "pacman -S --noconfirm openssh"
	case "apk":
		return "apk add --no-cache openssh-client openssh-server"
	default:
		return ""
	}
}
