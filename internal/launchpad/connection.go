package launchpad

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

type HostKey struct {
	Algorithm   string `json:"algorithm"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   string `json:"publicKey"`
}

type ConnectionInfo struct {
	Address    string    `json:"address"`
	Port       int       `json:"port"`
	User       string    `json:"user"`
	SSHCommand string    `json:"sshCommand"`
	SSHConfig  string    `json:"sshConfig"`
	HostKeys   []HostKey `json:"hostKeys"`
}

var simpleLoginName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

// FormatConnectionInfo is the single formatter used for controller handoff.
// Non-ASCII usernames use an ASCII alias and the User directive instead of
// assuming that the controller can pass the username through its shell argv.
func FormatConnectionInfo(user, address string, port int, keys []HostKey) (ConnectionInfo, error) {
	ip, err := netip.ParseAddr(address)
	if err != nil || ip.IsUnspecified() || ip.IsMulticast() || ip.Zone() != "" || port < 1 || port > 65535 {
		return ConnectionInfo{}, fmt.Errorf("invalid SSH connection address or port")
	}
	if strings.TrimSpace(user) == "" || len(user) > 256 || !utf8.ValidString(user) || strings.ContainsAny(user, "\"\\%$#") || strings.ContainsFunc(user, unicode.IsControl) {
		return ConnectionInfo{}, fmt.Errorf("target username cannot be represented safely in SSH configuration")
	}
	address = ip.String()
	suffix := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d", user, address, port)))
	alias := fmt.Sprintf("slp-%x", suffix[:6])
	config := fmt.Sprintf("Host %s\n    HostName %s\n    Port %d\n    User \"%s\"\n    IdentityFile ~/.ssh/REPLACE_WITH_CONTROLLER_KEY\n    IdentitiesOnly yes\n", alias, address, port, user)
	command := "ssh " + alias
	if simpleLoginName.MatchString(user) {
		command = fmt.Sprintf("ssh -p %d -l %s %s", port, user, address)
	}
	return ConnectionInfo{Address: address, Port: port, User: user, SSHCommand: command, SSHConfig: config, HostKeys: slices.Clone(keys)}, nil
}

func (c ConnectionInfo) Text() string {
	var output strings.Builder
	fmt.Fprintln(&output, c.SSHCommand)
	fmt.Fprintln(&output, "\nOpenSSH configuration:")
	fmt.Fprint(&output, c.SSHConfig)
	fmt.Fprintln(&output, "\nSSH host key fingerprints:")
	for _, key := range c.HostKeys {
		fmt.Fprintln(&output, key.Algorithm, key.Fingerprint)
	}
	return output.String()
}

// sshd -T enumerates the effective HostKey files, not just the platform
// defaults. Read only their public companions; never load host private keys.
func readHostKeys(configured []string, platform Platform) []HostKey {
	seen := map[string]bool{}
	var keys []HostKey
	for _, path := range configured {
		if platform == PlatformWindows && strings.HasPrefix(strings.ToUpper(path), "__PROGRAMDATA__") {
			path = programDataDir() + path[len("__PROGRAMDATA__"):]
		}
		if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") {
			continue
		}
		data, err := readHostPublicKey(path + ".pub")
		if err != nil {
			continue
		}
		key, err := parseControllerPublicKey(string(data))
		if err != nil {
			continue
		}
		fingerprint := ssh.FingerprintSHA256(key)
		if !seen[fingerprint] {
			fields := strings.Fields(string(ssh.MarshalAuthorizedKey(key)))
			keys = append(keys, HostKey{key.Type(), fingerprint, strings.Join(fields, " ")})
			seen[fingerprint] = true
		}
	}
	return keys
}

func readHostPublicKey(path string) ([]byte, error) {
	// #nosec G304 -- path comes from the effective sshd policy, and only its public companion is opened.
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16*1024 {
		return nil, fmt.Errorf("unavailable or invalid SSH host public key")
	}
	// #nosec G304 -- reading the .pub file identified by the local administrator's sshd policy.
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(opened, info) {
		return nil, fmt.Errorf("SSH host public key path changed during Verify")
	}
	return io.ReadAll(io.LimitReader(file, 16*1024+1))
}

func verifiedConnection(profile Profile, snapshot Snapshot) (*ConnectionInfo, error) {
	if !profile.configuresSSH() {
		return nil, nil
	}
	if len(snapshot.HostKeys) == 0 {
		return nil, fmt.Errorf("no readable public host key from the effective sshd configuration")
	}
	var addresses []string
	if profile.Transport.Mode == "tailnet" {
		addresses = []string{snapshot.Tailscale.IP}
	} else {
		addresses = append(slices.Clone(snapshot.Network.LANIPs), "127.0.0.1")
	}
	for _, address := range addresses {
		if result, err := FormatConnectionInfo(snapshot.TargetUser, address, profile.SSH.Port, snapshot.HostKeys); err == nil {
			return &result, nil
		}
	}
	return nil, fmt.Errorf("no usable SSH connection address or target username was found")
}
