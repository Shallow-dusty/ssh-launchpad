package launchpad

import (
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Shallow-dusty/ssh-launchpad/internal/components"
	"golang.org/x/crypto/ssh"
	"gopkg.in/yaml.v3"
)

var supportedPublicKeyTypes = map[string]bool{
	ssh.KeyAlgoED25519:                   true,
	ssh.KeyAlgoRSA:                       true,
	ssh.KeyAlgoECDSA256:                  true,
	ssh.KeyAlgoECDSA384:                  true,
	ssh.KeyAlgoECDSA521:                  true,
	"sk-ssh-ed25519@openssh.com":         true,
	"sk-ecdsa-sha2-nistp256@openssh.com": true,
}

func ValidatePublicKey(value string) error {
	_, err := parseControllerPublicKey(value)
	return err
}

func parseControllerPublicKey(value string) (ssh.PublicKey, error) {
	value = strings.TrimSpace(value)
	if len(value) == 0 || len(value) > 16*1024 {
		return nil, errors.New("public key must contain between 1 and 16384 bytes")
	}
	if strings.Contains(strings.ToUpper(value), "PRIVATE KEY") {
		return nil, errors.New("private keys are not accepted")
	}
	if strings.ContainsAny(value, "\r\n\x00") {
		return nil, errors.New("public key must occupy exactly one line")
	}
	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(value))
	fields := strings.Fields(value)
	if err != nil || len(fields) < 2 || fields[0] != key.Type() || len(rest) != 0 || len(options) != 0 {
		return nil, errors.New("value is not a supported OpenSSH public key")
	}
	if !supportedPublicKeyTypes[key.Type()] {
		return nil, fmt.Errorf("unsupported OpenSSH public key type %q", key.Type())
	}
	if cryptoKey, ok := key.(ssh.CryptoPublicKey); ok {
		if rsaKey, ok := cryptoKey.CryptoPublicKey().(*rsa.PublicKey); ok && rsaKey.N.BitLen() < 2048 {
			return nil, errors.New("RSA public keys must be at least 2048 bits")
		}
	}
	return key, nil
}

func publicKeyFingerprint(value string) (string, error) {
	key, err := parseControllerPublicKey(value)
	if err != nil {
		return "", err
	}
	return ssh.FingerprintSHA256(key), nil
}

func DefaultProfile() Profile {
	return Profile{
		SchemaVersion: SchemaVersion,
		Name:          "default",
		Target:        TargetProfile{Platform: PlatformAuto},
		SSH: SSHProfile{
			Enabled:                true,
			Port:                   22,
			PublicKeys:             []string{},
			PasswordAuthentication: false,
			AdminAccessMode:        AdminTargetUserOnly,
		},
		Transport: TransportProfile{Mode: "tailnet", Install: false},
		Exposure:  ExposureProfile{Mode: "tailnet", CustomCIDRs: []string{}, FirewallPolicy: FirewallStrict},
		Download: DownloadProfile{
			Strategy: "official",
			Retries:  3,
		},
		Safety: SafetyProfile{
			ConfirmHighRisk:      true,
			PreventSelfCut:       true,
			ScheduledDelaySecond: 20,
			AutoRollback:         true,
		},
		Advanced: AdvancedProfile{
			WindowsSSHService: "sshd",
			LinuxSSHService:   "auto",
			MacOSSSHLabel:     "com.openssh.sshd",
		},
		Labels: map[string]string{},
	}
}

func LoadProfile(path string) (Profile, error) {
	if path == "" {
		p := DefaultProfile()
		return p, p.Validate()
	}
	file, err := os.Open(path)
	if err != nil {
		return Profile{}, fmt.Errorf("read profile: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 1024*1024+1))
	if err != nil {
		return Profile{}, fmt.Errorf("read profile: %w", err)
	}
	if len(data) > 1024*1024 {
		return Profile{}, errors.New("profile must not exceed 1 MiB")
	}
	p := DefaultProfile()
	switch strings.ToLower(filepath.Ext(path)) {
	case ".yaml", ".yml":
		err = yaml.Unmarshal(data, &p)
	default:
		err = json.Unmarshal(data, &p)
	}
	if err != nil {
		return Profile{}, fmt.Errorf("parse profile: %w", err)
	}
	if err := p.Validate(); err != nil {
		return Profile{}, err
	}
	return p, nil
}

func (p Profile) Validate() error {
	var errs []error
	if p.SchemaVersion != SchemaVersion {
		errs = append(errs, fmt.Errorf("schemaVersion must be %d", SchemaVersion))
	}
	if strings.TrimSpace(p.Name) == "" {
		errs = append(errs, errors.New("name is required"))
	} else if len(p.Name) > 128 {
		errs = append(errs, errors.New("name must not exceed 128 bytes"))
	}
	switch p.Target.Platform {
	case PlatformAuto, PlatformWindows, PlatformLinux, PlatformMacOS, PlatformWSL:
	default:
		errs = append(errs, fmt.Errorf("unsupported target platform %q", p.Target.Platform))
	}
	if p.SSH.Port < 1 || p.SSH.Port > 65535 {
		errs = append(errs, errors.New("ssh.port must be between 1 and 65535"))
	}
	switch p.SSH.AdminAccessMode {
	case "", AdminTargetUserOnly, AdminShared:
	default:
		errs = append(errs, errors.New("ssh.adminAccessMode must be target-user-only or administrators-shared"))
	}
	if len(p.SSH.PublicKeys) > 128 {
		errs = append(errs, errors.New("ssh.publicKeys may contain at most 128 keys"))
	} else {
		for i, key := range p.SSH.PublicKeys {
			if err := ValidatePublicKey(key); err != nil {
				errs = append(errs, fmt.Errorf("ssh.publicKeys[%d]: %w", i, err))
			}
		}
	}
	switch p.Transport.Mode {
	case "tailnet", "lan", "custom", "none":
	default:
		errs = append(errs, fmt.Errorf("unsupported transport.mode %q", p.Transport.Mode))
	}
	if v := p.Transport.ExpectedTailnet; v != "" && (p.Transport.Mode != "tailnet" || len(v) > 253 || strings.TrimSpace(v) != v || strings.ContainsAny(v, "\r\n\x00 /")) {
		errs = append(errs, errors.New("invalid expected Tailnet name"))
	}
	if authKey := strings.TrimSpace(p.Transport.AuthKey); authKey != "" {
		if p.Transport.Mode != "tailnet" {
			errs = append(errs, errors.New("transport.authKey requires transport.mode tailnet"))
		}
		if len(authKey) > 4096 || strings.ContainsAny(authKey, "\r\n\x00") {
			errs = append(errs, errors.New("transport.authKey must be a single value no longer than 4096 bytes"))
		} else if !strings.HasPrefix(authKey, "tskey-auth-") {
			errs = append(errs, errors.New("transport.authKey must be a Tailscale auth key beginning with tskey-auth-"))
		}
	}
	switch p.Exposure.Mode {
	case "tailnet", "lan", "custom", "none":
	default:
		errs = append(errs, fmt.Errorf("unsupported exposure.mode %q", p.Exposure.Mode))
	}
	switch p.Exposure.FirewallPolicy {
	case "", FirewallStrict, FirewallScopedAssist, FirewallNone:
	default:
		errs = append(errs, errors.New("exposure.firewallPolicy must be strict, scoped-assist or none"))
	}
	if p.Exposure.FirewallPolicy == FirewallScopedAssist && p.Exposure.Mode != "tailnet" && p.Exposure.Mode != "custom" {
		errs = append(errs, errors.New("scoped-assist firewall policy requires Tailnet or explicit CIDRs"))
	}
	if p.SSH.PasswordAuthentication && p.firewallPolicy() != FirewallStrict {
		errs = append(errs, errors.New("scoped-assist and none firewall policies require public-key-only SSH"))
	}
	if p.Exposure.Mode == "tailnet" && p.Transport.Mode != "tailnet" {
		errs = append(errs, errors.New("tailnet exposure requires transport.mode tailnet"))
	}
	if p.Exposure.Mode == "custom" && len(p.Exposure.CustomCIDRs) == 0 {
		errs = append(errs, errors.New("custom exposure requires customCidrs"))
	}
	if len(p.Exposure.CustomCIDRs) > 128 {
		errs = append(errs, errors.New("exposure.customCidrs may contain at most 128 networks"))
	}
	for _, cidr := range p.Exposure.CustomCIDRs {
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			errs = append(errs, fmt.Errorf("invalid custom CIDR %q", cidr))
		}
	}
	switch p.Download.Strategy {
	case "official", "package-manager", "mirror", "proxy", "offline", "cache":
	default:
		errs = append(errs, fmt.Errorf("unsupported download.strategy %q", p.Download.Strategy))
	}
	if err := components.ValidateSelection(p.Components); err != nil {
		errs = append(errs, err)
	}
	if p.Download.OpenSSHProvider != "" && p.Download.OpenSSHProvider != components.WindowsCapability && p.Download.OpenSSHProvider != components.MSIOfficial {
		errs = append(errs, errors.New("download.openSshProvider must be windows-capability or msi-official"))
	}
	if len(p.Download.OfflineDir) > 4096 || strings.ContainsAny(p.Download.OfflineDir, "\x00\r\n") {
		errs = append(errs, errors.New("invalid download.offlineDir"))
	}
	if p.Download.Strategy == "mirror" {
		if err := validateHTTPSURL(p.Download.MirrorBaseURL); err != nil {
			errs = append(errs, fmt.Errorf("mirrorBaseUrl: %w", err))
		}
	}
	if p.Download.Strategy == "proxy" {
		if err := validateProxyURL(p.Download.ProxyURL); err != nil {
			errs = append(errs, fmt.Errorf("proxyUrl: %w", err))
		}
	}
	if p.Download.Strategy == "offline" {
		if strings.TrimSpace(p.Download.OfflineBundle) == "" {
			errs = append(errs, errors.New("offline strategy requires offlineBundle"))
		}
		digest := strings.TrimSpace(p.Download.OfflineSHA256)
		if decoded, err := hex.DecodeString(digest); err != nil || len(decoded) != sha256.Size {
			errs = append(errs, errors.New("offline strategy requires a 64-character offlineSha256"))
		}
	}
	if p.Download.Retries < 0 || p.Download.Retries > 10 {
		errs = append(errs, errors.New("download.retries must be between 0 and 10"))
	}
	if p.Safety.ScheduledDelaySecond < 5 || p.Safety.ScheduledDelaySecond > 3600 {
		errs = append(errs, errors.New("scheduledDelaySeconds must be between 5 and 3600"))
	}
	if len(p.Labels) > 64 {
		errs = append(errs, errors.New("labels may contain at most 64 entries"))
	}
	for key, value := range p.Labels {
		if len(key) > 128 || len(value) > 1024 {
			errs = append(errs, errors.New("label keys must not exceed 128 bytes and values must not exceed 1024 bytes"))
			break
		}
	}
	return errors.Join(errs...)
}

func (p Profile) HasComponent(id string) bool {
	if p.Components == nil {
		return id != components.Telemetry && id != components.GUI
	}
	for _, selected := range p.Components {
		if selected == id {
			return true
		}
	}
	return false
}

func (p Profile) configuresSSH() bool {
	return p.SSH.Enabled && p.HasComponent(components.SSHHardening)
}

func (p Profile) firewallPolicy() FirewallPolicy {
	if !p.HasComponent(components.Firewall) || p.Exposure.Mode == "none" || p.Exposure.FirewallPolicy == FirewallNone {
		return FirewallNone
	}
	if p.Exposure.FirewallPolicy == FirewallScopedAssist {
		return FirewallScopedAssist
	}
	return FirewallStrict
}

func validateHTTPSURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if u.Scheme != "https" || u.Host == "" || u.User != nil {
		return errors.New("must be an absolute HTTPS URL without embedded credentials")
	}
	return nil
}

func validateProxyURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be an absolute HTTP or HTTPS proxy URL")
	}
	return nil
}
