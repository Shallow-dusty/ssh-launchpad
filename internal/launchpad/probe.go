package launchpad

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type Probe interface {
	Check(context.Context, Profile) (Snapshot, error)
}

type SystemProbe struct{}

// probeOverallBudget bounds the wall clock of a whole Check: independent
// probe groups run concurrently, so one slow helper command (for example a
// powershell child suspended by antivirus software on a consumer Windows
// machine) degrades into a recorded probe error instead of stretching the
// check into minutes with only a spinner for feedback.
var probeOverallBudget = 75 * time.Second

func (SystemProbe) Check(ctx context.Context, profile Profile) (Snapshot, error) {
	platform := detectPlatform()
	host, _ := os.Hostname()
	s := Snapshot{
		Timestamp:        time.Now().UTC(),
		Platform:         platform,
		Arch:             runtime.GOARCH,
		Hostname:         host,
		SessionTransport: detectSessionTransport(),
		PlatformDetails:  map[string]any{},
	}
	if platform != PlatformWindows {
		s.TargetUser, s.TargetUserIsAdmin = targetUserIdentity()
	}
	s.IsAdministrator = detectAdministrator(ctx, platform)
	s.PackageManager = detectPackageManager(platform, exec.LookPath)
	s.SSHClient = probeCapability(ctx, "ssh", "-V")

	probeCtx, cancelProbe := context.WithTimeout(ctx, probeOverallBudget)
	defer cancelProbe()
	// The SSH group owns its snapshot until the join. Other probes write
	// separate values because the SSH policy helpers copy the snapshot.
	var network NetworkState
	var tailscale TransportState
	var firewall FirewallState
	var firewallErr error
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		inspectProbedSSH(probeCtx, &s, profile)
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		network = probeNetwork(probeCtx)
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		tailscale = probeTailscale(probeCtx)
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		firewall, firewallErr = probeFirewall(probeCtx, platform, profile.SSH.Port, profile.firewallPolicy())
	}()
	wg.Wait()
	s.Network, s.Tailscale, s.Firewall = network, tailscale, firewall
	if (platform == PlatformLinux || platform == PlatformWSL) && profile.Transport.Mode == "tailnet" && profile.Transport.Install && !tailscale.Online {
		info, err := os.Stat("/run/systemd/system")
		s.systemdBooted = err == nil && info.IsDir()
		if s.systemdBooted && tailscale.Installed {
			out, err := runCommand(probeCtx, 5*time.Second, "systemctl", "show", "--property=ActiveState", "--value", "tailscaled.service")
			s.tailscaledInactive = err == nil && strings.TrimSpace(string(out)) == "inactive"
		}
	}
	if (platform == PlatformLinux || platform == PlatformWSL) &&
		profile.Transport.Mode == "tailnet" && profile.Transport.Install && profile.Download.Strategy == "package-manager" && !tailscale.Installed {
		switch s.PackageManager {
		case "apt-get":
			s.tailscalePackageAvailable = probeAPTTailscalePackage(probeCtx, runCommand)
		case "dnf", "yum":
			s.tailscalePackageAvailable = probeRPMTailscalePackage(probeCtx, s.PackageManager, runCommand)
		}
	}
	if firewallErr != nil {
		var commandError *exec.ExitError
		s.firewallReadLimited = !s.IsAdministrator && (errors.Is(firewallErr, errUnixFirewallAccessDenied) || errors.Is(firewallErr, os.ErrPermission) || (platform == PlatformWindows && errors.As(firewallErr, &commandError)))
		s.ProbeErrors = append(s.ProbeErrors, fmt.Sprintf("firewall: %v", firewallErr))
	}
	if ctx.Err() == nil && probeCtx.Err() != nil {
		s.ProbeErrors = append(s.ProbeErrors, fmt.Sprintf("overall: %v; helper commands may be suspended by antivirus or security software", probeCtx.Err()))
	}
	s.AuthorizedKeysChecked, s.AuthorizedKeysMatch, s.AuthorizedKeysCount = probeAuthorizedKeys(s, profile)
	if platform == PlatformWSL {
		s.PlatformDetails["hostLayer"] = "wsl"
		s.Warnings = append(s.Warnings, "WSL is treated as a separate target; Windows host state was not inferred.")
	}
	if profile.Target.Platform != PlatformAuto && profile.Target.Platform != platform {
		s.Warnings = append(s.Warnings, fmt.Sprintf("profile targets %s but this process detected %s", profile.Target.Platform, platform))
	}
	return s, nil
}

func inspectProbedSSH(ctx context.Context, s *Snapshot, profile Profile) {
	if checksSELinuxPort(profile, s.Platform) {
		if err := probeSELinuxPort(ctx, profile.SSH.Port); err != nil {
			s.selinuxPortError = err.Error()
			s.ProbeErrors = append(s.ProbeErrors, s.selinuxPortError)
		} else {
			s.selinuxValidatedPort = profile.SSH.Port
		}
	}
	s.SSHServer, s.SSHService, s.SSHPort = probeSSHServer(ctx, s.Platform, profile)
	if s.Platform == PlatformWindows {
		target, err := resolveWindowsTarget(ctx)
		if err != nil {
			s.SSHPolicyError = err.Error()
			return
		}
		s.windowsTarget = target
		s.TargetUser, s.TargetUserIsAdmin = target.Name, target.Admin
		if !s.SSHClient.Installed && s.SSHServer.Path != "" && s.SSHService.BindingError == "" {
			path := filepath.Join(filepath.Dir(s.SSHServer.Path), "ssh.exe")
			// An MSI can install both programs before the parent PATH is refreshed.
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				s.SSHClient = Capability{Installed: true, Path: path}
			}
		}
	}
	if !s.SSHServer.Installed || s.SSHService.BindingError != "" ||
		(s.SSHServer.BinaryExists != nil && !*s.SSHServer.BinaryExists) {
		return
	}
	config := sshConfigPath(s.Platform)
	if s.Platform == PlatformWindows {
		config = s.SSHService.ConfigPath
	}
	evidence, err := readSSHPolicyEvidence(config, s.Platform)
	if errors.Is(err, errSSHPolicyNotInitialized) {
		s.SSHPolicyNotInitialized = true
		evidence, err = readSSHPolicyEvidence(filepath.Join(filepath.Dir(s.SSHServer.Path), "sshd_config_default"), s.Platform)
	}
	if err != nil {
		recordSSHPolicyFailure(ctx, s, err, probeSSHEffectiveConfig)
		return
	}
	s.windowsStockAdminMatch = evidence.windowsStockAdmin
	s.windowsManagedAdminTarget = evidence.windowsAdminTarget
	if s.Platform == PlatformWindows {
		if err := selectWindowsKeyPolicy(s, profile); err != nil {
			s.SSHPolicyError = err.Error()
			return
		}
	}
	if s.SSHPolicyNotInitialized {
		// The packaged template is inspectable even if host keys and the
		// live config do not yet exist. Only the projected key path is known.
		s.SSHAuthorizedKeysFileChecked = s.SSHAuthorizedKeysFile != ""
		return
	}
	s.SSHConfigValid = probeSSHConfig(ctx, *s)
	effective := probeSSHEffectiveConfig(ctx, *s)
	s.SSHPorts = effective.Ports
	if effective.Checked {
		// -T parsed the effective policy, including the supported per-user
		// Match on Windows. For a planned scope transition, only inspect keys
		// in the destination path, never count keys from the path being left.
		s.SSHConfigValid = true
		if s.SSHAdminScopeDrift {
			s.SSHAuthorizedKeysFileChecked = true
		} else if path, err := resolveEffectiveAuthorizedKeysPath(effective.AuthorizedKeysFile, *s); err == nil {
			s.SSHAuthorizedKeysFileChecked = true
			s.SSHAuthorizedKeysFile = path
		} else {
			s.SSHPolicyError = err.Error()
		}
		s.HostKeys = readHostKeys(effective.HostKeyPaths, s.Platform)
	}
	recordSSHAuth(s, effective)
}

// Keep inventory separate from permission to manage a policy. On macOS -T
// prints the daemon's settings; it does not run AuthorizedKeysCommand. Do
// not resolve key paths, inspect keys or clear the planner blocker here.
func recordSSHPolicyFailure(ctx context.Context, s *Snapshot, err error, probe func(context.Context, Snapshot) effectiveSSHConfig) {
	s.SSHPolicyError = err.Error()
	s.sshPolicyAccessDenied = errors.Is(err, os.ErrPermission)
	if s.Platform == PlatformMacOS && errors.Is(err, errExternalKeysCommand) {
		effective := probe(ctx, *s)
		s.SSHConfigValid = effective.Checked
		s.SSHPorts = effective.Ports
		recordSSHAuth(s, effective)
	}
}

func recordSSHAuth(s *Snapshot, effective effectiveSSHConfig) {
	s.SSHAuthenticationChecked = effective.Checked
	s.SSHPasswordAuthentication = effective.PasswordAuthentication
	s.SSHKbdInteractiveAuthentication = effective.KbdInteractiveAuthentication
	s.SSHPubkeyAuthentication = effective.PubkeyAuthentication
}

func selectWindowsKeyPolicy(s *Snapshot, profile Profile) error {
	if s.windowsManagedAdminTarget != "" && s.windowsManagedAdminTarget != s.TargetUser {
		return errors.New("OpenSSH has a managed key policy for another local user; end that session or roll back before repurposing it")
	}
	if profile.SSH.AdminAccessMode == AdminShared && s.TargetUserIsAdmin {
		if !s.windowsStockAdminMatch {
			return errors.New("administrators-shared requires the stock Windows Administrators Match block")
		}
		s.SSHAuthorizedKeysFile = filepath.Join(programDataDir(), "ssh", "administrators_authorized_keys")
		s.SSHAdminScopeDrift = s.windowsManagedAdminTarget != ""
		return nil
	}
	s.SSHAuthorizedKeysFile = ""
	path, err := authorizedKeysPath(*s)
	if err != nil {
		return err
	}
	s.SSHAuthorizedKeysFile = path
	s.SSHAdminScopeDrift = s.TargetUserIsAdmin && s.windowsStockAdminMatch && s.windowsManagedAdminTarget == ""
	return nil
}

func detectPlatform() Platform {
	switch runtime.GOOS {
	case "windows":
		return PlatformWindows
	case "darwin":
		return PlatformMacOS
	default:
		if os.Getenv("WSL_INTEROP") != "" || strings.Contains(strings.ToLower(readSmallFile("/proc/version")), "microsoft") {
			return PlatformWSL
		}
		return PlatformLinux
	}
}

func detectPackageManager(platform Platform, lookPath func(string) (string, error)) string {
	var candidates []string
	switch platform {
	case PlatformLinux, PlatformWSL:
		candidates = []string{"apt-get", "dnf", "yum", "zypper", "pacman", "apk"}
	case PlatformMacOS:
		candidates = []string{"brew"}
	case PlatformWindows:
		candidates = []string{"winget"}
	}
	for _, name := range candidates {
		if _, err := lookPath(name); err == nil {
			return name
		}
	}
	return ""
}

func probeCapability(ctx context.Context, name string, args ...string) Capability {
	path, err := exec.LookPath(name)
	if err != nil {
		return Capability{}
	}
	out, _ := runCommand(ctx, 5*time.Second, path, args...)
	return Capability{Installed: true, Path: path, Version: strings.TrimSpace(string(out))}
}

func tailscaleExecutable(platform Platform) string {
	if platform != PlatformWindows {
		if path, err := exec.LookPath("tailscale"); err == nil {
			return path
		}
	}
	var candidates []string
	switch platform {
	case PlatformMacOS:
		candidates = []string{"/Applications/Tailscale.app/Contents/MacOS/Tailscale"}
	case PlatformWindows:
		if root := nativeWindowsProgramFiles(); root != "" {
			for _, subdir := range []string{"Tailscale", "Tailscale IPN"} {
				candidates = append(candidates, filepath.Join(root, subdir, "tailscale.exe"))
			}
		}
	}
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return "tailscale"
}

func probeTailscale(ctx context.Context) TransportState {
	path := tailscaleExecutable(detectPlatform())
	if path == "tailscale" {
		return TransportState{}
	}
	out, err := runCommand(ctx, 8*time.Second, path, "status", "--json")
	if err != nil {
		return TransportState{Installed: true, State: strings.TrimSpace(string(out))}
	}
	var raw struct {
		BackendState   string   `json:"BackendState"`
		TailscaleIPs   []string `json:"TailscaleIPs"`
		CurrentTailnet struct {
			Name           string
			MagicDNSSuffix string
		}
		Self struct {
			Online bool
			ID     string
		}
	}
	if json.Unmarshal(out, &raw) != nil {
		return TransportState{Installed: true, State: "unknown"}
	}
	ip := ""
	if len(raw.TailscaleIPs) > 0 {
		ip = raw.TailscaleIPs[0]
	}
	return TransportState{Installed: true, Online: raw.BackendState == "Running", IP: ip, State: raw.BackendState,
		NodeID: raw.Self.ID, Tailnet: raw.CurrentTailnet.Name, MagicDNSSuffix: raw.CurrentTailnet.MagicDNSSuffix}
}

func probeNetwork(ctx context.Context) NetworkState {
	lookup := func(host string) error {
		lookupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		_, err := net.DefaultResolver.LookupHost(lookupCtx, host)
		return err
	}
	ghErr := lookup("github.com")
	tsErr := lookup("controlplane.tailscale.com")
	lanIPs, lanScopes := localNetworkAddresses()
	return NetworkState{
		GitHubDNS:    ghErr == nil,
		TailscaleDNS: tsErr == nil,
		ProxySet:     os.Getenv("HTTPS_PROXY") != "" || os.Getenv("https_proxy") != "",
		LANIPs:       lanIPs,
		LANScopes:    lanScopes,
	}
}

func localNetworkAddresses() ([]string, []string) {
	var ips []string
	var scopes []string
	seenIP := map[string]bool{}
	seenScope := map[string]bool{}
	tailnetV6 := &net.IPNet{IP: net.ParseIP("fd7a:115c:a1e0::"), Mask: net.CIDRMask(48, 128)}
	interfaces, _ := net.Interfaces()
	for _, networkInterface := range interfaces {
		if networkInterface.Flags&net.FlagUp == 0 || networkInterface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := networkInterface.Addrs()
		for _, address := range addresses {
			ip, network, err := net.ParseCIDR(address.String())
			if err != nil || ip.IsLoopback() || ip.IsUnspecified() || !ip.IsPrivate() || tailnetV6.Contains(ip) {
				continue
			}
			ipText := ip.String()
			scope := network.String()
			if !seenIP[ipText] {
				ips = append(ips, ipText)
				seenIP[ipText] = true
			}
			if !seenScope[scope] {
				scopes = append(scopes, scope)
				seenScope[scope] = true
			}
		}
	}
	return ips, scopes
}

func commandSuccess(ctx context.Context, name string, args ...string) bool {
	_, err := runCommand(ctx, 8*time.Second, name, args...)
	return err == nil
}

func runJSON(ctx context.Context, target any, name string, args ...string) error {
	out, err := runCommand(ctx, 12*time.Second, name, args...)
	if err != nil {
		return err
	}
	return json.Unmarshal(out, target)
}

func runCommand(ctx context.Context, timeout time.Duration, name string, args ...string) ([]byte, error) {
	commandCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// #nosec G204 G702 -- probe executables and argument templates are fixed by this package; profile values are passed as individual argv entries.
	cmd := exec.CommandContext(commandCtx, name, args...)
	configureChildProcess(cmd)
	return cmd.CombinedOutput()
}

func readSmallFile(path string) string {
	data, _ := os.ReadFile(path)
	if len(data) > 8192 {
		data = data[:8192]
	}
	return string(data)
}
