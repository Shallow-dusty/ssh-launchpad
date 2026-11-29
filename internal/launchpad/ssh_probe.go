package launchpad

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

func probeSSHServer(ctx context.Context, platform Platform, profile Profile) (Capability, ServiceState, int) {
	service := ServiceState{Name: profile.Advanced.LinuxSSHService}
	switch platform {
	case PlatformWindows:
		return systemWindowsSSHServer(ctx, profile.SSH.Port)
	case PlatformMacOS:
		service.Name = profile.Advanced.MacOSSSHLabel
		_, err := runCommand(ctx, 8*time.Second, "launchctl", "print", "system/com.openssh.sshd")
		path, pathErr := exec.LookPath("sshd")
		return Capability{Installed: pathErr == nil, Path: path}, ServiceState{Name: service.Name, Installed: pathErr == nil, Running: err == nil}, configuredSSHPort(ctx, path)
	default:
		name := profile.Advanced.LinuxSSHService
		if name == "" || name == "auto" {
			name = firstExistingService(ctx, "sshd", "ssh")
		}
		service.Name = name
		path, pathErr := exec.LookPath("sshd")
		active := commandSuccess(ctx, "systemctl", "is-active", "--quiet", name)
		enabled := commandSuccess(ctx, "systemctl", "is-enabled", "--quiet", name)
		port := 0
		if active {
			port = configuredSSHPort(ctx, path)
		}
		return Capability{Installed: pathErr == nil, Path: path}, ServiceState{Name: name, Installed: pathErr == nil, Running: active, StartPolicy: map[bool]string{true: "enabled", false: "disabled"}[enabled]}, port
	}
}

func configuredSSHPort(ctx context.Context, sshdPath string) int {
	if sshdPath == "" {
		return 0
	}
	out, err := runCommand(ctx, 8*time.Second, sshdPath, "-T")
	if err != nil {
		return 0
	}
	return parseConfiguredSSHPort(out)
}

type effectiveSSHConfig struct {
	Ports                        []int
	Checked                      bool
	PasswordAuthentication       bool
	KbdInteractiveAuthentication bool
	PubkeyAuthentication         bool
	AuthorizedKeysFile           string
	HostKeyPaths                 []string
}

// Source inspection limits which Match policies can reach this probe.
// On Windows -C resolves stock/group and managed per-user key paths for the
// initiating account rather than the elevated helper's account.
func probeSSHEffectiveConfig(ctx context.Context, snapshot Snapshot) effectiveSSHConfig {
	path, args := sshValidationCommand(snapshot, "-T")
	if path == "" {
		return effectiveSSHConfig{}
	}
	if snapshot.Platform == PlatformWindows && (snapshot.windowsStockAdminMatch || snapshot.windowsManagedAdminTarget != "") {
		if !validWindowsMatchUser(snapshot.TargetUser) {
			return effectiveSSHConfig{}
		}
		args = append(args, "-C", "user="+windowsMatchUser(snapshot.TargetUser)+",host=localhost,addr=127.0.0.1")
	}
	out, err := runCommand(ctx, 8*time.Second, path, args...)
	if err != nil {
		return effectiveSSHConfig{}
	}
	return parseEffectiveSSHConfig(out)
}

func parseEffectiveSSHConfig(out []byte) effectiveSSHConfig {
	values := map[string]string{}
	var hostKeyPaths []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if option, value, ok := strings.Cut(line, " "); ok {
			option, value = strings.ToLower(option), strings.TrimSpace(value)
			if option == "hostkey" {
				hostKeyPaths = append(hostKeyPaths, value)
			}
			values[option] = value
		}
	}
	password, hasPassword := values["passwordauthentication"]
	keyboard, hasKeyboard := values["kbdinteractiveauthentication"]
	pubkey, hasPubkey := values["pubkeyauthentication"]
	return effectiveSSHConfig{
		Ports:                        parseConfiguredSSHPorts(out),
		Checked:                      hasPassword && hasKeyboard && hasPubkey,
		PasswordAuthentication:       strings.EqualFold(password, "yes"),
		KbdInteractiveAuthentication: strings.EqualFold(keyboard, "yes"),
		PubkeyAuthentication:         strings.EqualFold(pubkey, "yes"),
		AuthorizedKeysFile:           values["authorizedkeysfile"],
		HostKeyPaths:                 hostKeyPaths,
	}
}

func parseConfiguredSSHPort(out []byte) int {
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "port" {
			if port, parseErr := strconv.Atoi(fields[1]); parseErr == nil {
				return port
			}
		}
	}
	return 0
}

func firstExistingService(ctx context.Context, names ...string) string {
	for _, name := range names {
		out, err := runCommand(ctx, 5*time.Second, "systemctl", "show", "-p", "LoadState", "--value", name)
		if err == nil && strings.TrimSpace(string(out)) != "not-found" {
			return name
		}
	}
	return names[0]
}

func sshValidationCommand(snapshot Snapshot, check string) (string, []string) {
	server, service := snapshot.SSHServer, snapshot.SSHService
	if !server.Installed || (server.BinaryExists != nil && !*server.BinaryExists) {
		return "", nil
	}
	if snapshot.Platform == PlatformWindows {
		if service.BindingError != "" || service.ConfigPath == "" || server.Path == "" {
			return "", nil
		}
		return server.Path, []string{check, "-f", service.ConfigPath}
	}
	return server.Path, []string{check}
}

func probeSSHConfig(ctx context.Context, snapshot Snapshot) bool {
	path, args := sshValidationCommand(snapshot, "-t")
	if path == "" {
		return false
	}
	_, err := runCommand(ctx, 8*time.Second, path, args...)
	return err == nil
}

// programDataDir returns the Windows ProgramData directory with a safe
// fallback matching the other probes in this package.
func programDataDir() string {
	if programData := os.Getenv("ProgramData"); programData != "" {
		return programData
	}
	return `C:\ProgramData`
}

// isAdminDefaultAuthorizedKeysPath reports whether the effective
// AuthorizedKeysFile printed by sshd -T is the stock per-user default that
// Win32-OpenSSH replaces with administrators_authorized_keys for admin-group
// users. Anything explicitly configured fails closed to the strict resolver.
func isAdminDefaultAuthorizedKeysPath(configured string, snapshot Snapshot) bool {
	fields := strings.Fields(configured)
	if len(fields) != 1 {
		return false
	}
	configured = fields[0]
	if strings.Contains(configured, "%") {
		return false
	}
	home, err := targetUserHome()
	if err != nil {
		return false
	}
	defaultPath := filepath.Join(home, ".ssh", "authorized_keys")
	if !filepath.IsAbs(configured) {
		configured = filepath.Join(home, configured)
	}
	return strings.EqualFold(filepath.Clean(configured), filepath.Clean(defaultPath))
}

func resolveEffectiveAuthorizedKeysPath(configured string, snapshot Snapshot) (string, error) {
	fields := strings.Fields(configured)
	// Windows reports the shared stock path as one value; ordinary per-user
	// defaults sometimes add .ssh/authorized_keys2 for that same user.
	if snapshot.Platform == PlatformWindows && len(fields) > 1 && !(len(fields) == 2 && fields[1] == ".ssh/authorized_keys2") {
		return "", errors.New("multiple Windows AuthorizedKeysFile locations could authorize other accounts or keys; review the custom SSH key policy with the host administrator (no key paths will be rewritten)")
	}
	if len(fields) == 0 {
		return "", errors.New("effective authorizedkeysfile is empty")
	}
	configured = fields[0]
	home, err := targetUserHome()
	if snapshot.windowsTarget != nil {
		home, err = snapshot.windowsTarget.Home, nil
	}
	if err != nil {
		return "", err
	}
	programData := os.Getenv("ProgramData")
	if programData == "" {
		programData = `C:\ProgramData`
	}
	configured = strings.ReplaceAll(configured, "%h", home)
	configured = strings.ReplaceAll(configured, "%u", snapshot.TargetUser)
	const windowsProgramDataMarker = "__PROGRAMDATA__"
	if strings.HasPrefix(strings.ToUpper(configured), windowsProgramDataMarker) {
		configured = programData + configured[len(windowsProgramDataMarker):]
	}
	configured = filepath.FromSlash(configured)
	if strings.Contains(configured, "%") {
		return "", errors.New("effective authorizedkeysfile contains an unresolved token")
	}
	if !filepath.IsAbs(configured) {
		configured = filepath.Join(home, configured)
	}
	configured = filepath.Clean(configured)
	expected, err := authorizedKeysPath(snapshot)
	if err != nil {
		return "", err
	}
	samePath := filepath.Clean(expected) == configured
	if snapshot.Platform == PlatformWindows {
		samePath = strings.EqualFold(filepath.Clean(expected), configured)
	}
	if !samePath {
		return "", fmt.Errorf("effective authorizedkeysfile %q is outside the supported target path %q", configured, expected)
	}
	return configured, nil
}

func probeAuthorizedKeys(snapshot Snapshot, profile Profile) (bool, bool, int) {
	if snapshot.SSHServer.Installed && !snapshot.SSHAuthorizedKeysFileChecked {
		return false, false, 0
	}
	path, err := authorizedKeysPath(snapshot)
	if err != nil {
		return false, false, 0
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, len(profile.SSH.PublicKeys) == 0, 0
	}
	if err != nil {
		return false, false, 0
	}
	existing := map[string]bool{}
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || bytes.HasPrefix(line, []byte{'#'}) {
			continue
		}
		key, _, _, rest, parseErr := ssh.ParseAuthorizedKey(line)
		if parseErr != nil || len(bytes.TrimSpace(rest)) != 0 {
			continue
		}
		existing[ssh.FingerprintSHA256(key)] = true
	}
	for _, declared := range profile.SSH.PublicKeys {
		fingerprint, fingerprintErr := publicKeyFingerprint(declared)
		if fingerprintErr != nil || !existing[fingerprint] {
			return true, false, len(existing)
		}
	}
	return true, true, len(existing)
}
