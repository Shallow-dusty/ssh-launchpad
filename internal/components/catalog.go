package components

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
)

const (
	OpenSSH      = "openssh"
	Tailscale    = "tailscale"
	SSHHardening = "ssh-hardening"
	Firewall     = "firewall"
	Telemetry    = "telemetry"
	GUI          = "gui"

	MSIOfficial       = "msi-official"
	PKGOfficial       = "pkg-official"
	WindowsCapability = "windows-capability"
	PackageManager    = "package-manager"

	MicrosoftPublisher = "Microsoft Corporation"
	TailscalePublisher = "Tailscale Inc."
	TailscaleDeveloper = "Developer ID Installer: Tailscale Inc. (W5364U7YZB)"
)

//go:embed catalog.json
var defaultCatalog []byte

type Catalog struct {
	SchemaVersion int         `json:"schemaVersion"`
	Components    []Component `json:"components"`
}

type Component struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Assist      bool      `json:"assist"`
	Variants    []Variant `json:"variants"`
}

type Variant struct {
	Platform string    `json:"platform"`
	Provider string    `json:"provider"`
	Version  string    `json:"version,omitempty"`
	Artifact *Artifact `json:"artifact,omitempty"`
}

type Artifact struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	SHA256    string `json:"sha256"`
	Bytes     int64  `json:"bytes"`
	Publisher string `json:"publisher"`
}

var assetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{1,127}$`)
var releaseVersion = regexp.MustCompile(`^[0-9][A-Za-z0-9.-]{1,63}$`)

func Embedded() (Catalog, error) { return Parse(defaultCatalog) }

func Parse(data []byte) (Catalog, error) {
	var c Catalog
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&c); err != nil || decoder.Decode(new(any)) != io.EOF || c.SchemaVersion != 1 {
		return Catalog{}, errors.New("invalid component catalog schema")
	}
	known := map[string]bool{OpenSSH: false, Tailscale: false, SSHHardening: false, Firewall: false, Telemetry: false, GUI: false}
	knownFilename := map[string]Artifact{}
	for _, component := range c.Components {
		if prior, ok := known[component.ID]; prior || !ok || component.Title == "" || component.Description == "" ||
			len(component.Variants) == 0 || component.Assist == (component.ID == GUI) {
			return Catalog{}, fmt.Errorf("invalid component declaration for %q", component.ID)
		}
		known[component.ID] = true
		seen := map[string]bool{}
		for _, variant := range component.Variants {
			k := variant.Platform + "/" + variant.Provider
			if !validPlatform(variant.Platform, true) || seen[k] || !validProvider(variant.Provider) {
				return Catalog{}, fmt.Errorf("invalid or duplicate variant for %q", component.ID)
			}
			seen[k] = true
			if variant.Provider == MSIOfficial || variant.Provider == PKGOfficial {
				if err := validateOfficialAsset(component.ID, variant); err != nil {
					return Catalog{}, err
				}
				if prior, ok := knownFilename[variant.Artifact.Name]; ok && prior != *variant.Artifact {
					return Catalog{}, errors.New("component cache filename collision")
				}
				knownFilename[variant.Artifact.Name] = *variant.Artifact
			} else if variant.Artifact != nil || variant.Version != "" {
				return Catalog{}, errors.New("only official artifact variants may declare downloads")
			}
		}
	}
	for id, present := range known {
		if !present {
			return Catalog{}, fmt.Errorf("component catalog is missing %q", id)
		}
	}
	return c, nil
}

func validProvider(provider string) bool {
	switch provider {
	case MSIOfficial, PKGOfficial, WindowsCapability, PackageManager, "system", "engine", "distribution":
		return true
	default:
		return false
	}
}

func validPlatform(platform string, allowWildcard bool) bool {
	os, arch, ok := strings.Cut(platform, "/")
	if !ok || !slices.Contains([]string{"windows", "macos", "linux", "wsl"}, os) {
		return false
	}
	return arch == "amd64" || arch == "arm64" || (allowWildcard && arch == "*")
}

func ValidatePlatform(platform string) error {
	if !validPlatform(platform, false) {
		return errors.New("platform must be windows|macos|linux|wsl followed by /amd64 or /arm64")
	}
	return nil
}

func validateOfficialAsset(id string, variant Variant) error {
	a := variant.Artifact
	if a == nil || !releaseVersion.MatchString(variant.Version) || !assetName.MatchString(a.Name) || a.Bytes <= 0 || a.Bytes > maxAssetBytes {
		return errors.New("official component asset requires version, filename and bounded size")
	}
	digest, err := hex.DecodeString(a.SHA256)
	if err != nil || len(digest) != sha256.Size || hex.EncodeToString(digest) != a.SHA256 {
		return errors.New("official component asset requires a lowercase SHA-256 digest")
	}
	u, err := url.Parse(a.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Hostname() != u.Host || u.User != nil ||
		u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || strings.Contains(a.URL, "#") || path.Base(u.Path) != a.Name {
		return errors.New("official component URL must be canonical HTTPS without credentials, query or fragment")
	}
	os, _, _ := strings.Cut(variant.Platform, "/")
	switch {
	case variant.Provider == MSIOfficial && os == "windows" && strings.HasSuffix(a.Name, ".msi"):
		if id == OpenSSH && u.Host == "github.com" && strings.HasPrefix(u.Path, "/PowerShell/Win32-OpenSSH/releases/download/"+variant.Version+"/") &&
			a.Publisher == MicrosoftPublisher {
			return nil
		}
		if id == Tailscale && tailscaleURL(u, a.Name, variant.Version) && a.Publisher == TailscalePublisher {
			return nil
		}
	case variant.Provider == PKGOfficial && os == "macos" && id == Tailscale && strings.HasSuffix(a.Name, ".pkg"):
		if tailscaleURL(u, a.Name, variant.Version) && a.Publisher == TailscaleDeveloper {
			return nil
		}
	}
	return errors.New("official component source, installer type or pinned publisher does not match the component")
}

func tailscaleURL(u *url.URL, name, version string) bool {
	return u.Host == "pkgs.tailscale.com" && u.Path == "/stable/"+name && strings.Contains(name, "-"+version+"-")
}

func (c Catalog) List(platform string) ([]Component, error) {
	if err := ValidatePlatform(platform); err != nil {
		return nil, err
	}
	platformOS, _, _ := strings.Cut(platform, "/")
	var result []Component
	for _, component := range c.Components {
		listed := component
		listed.Variants = nil
		for _, variant := range component.Variants {
			if variant.Platform == platform || variant.Platform == platformOS+"/*" {
				listed.Variants = append(listed.Variants, variant)
			}
		}
		if len(listed.Variants) > 0 {
			result = append(result, listed)
		}
	}
	return result, nil
}

func (c Catalog) OfficialAsset(id, platform string) (Variant, bool) {
	listed, err := c.List(platform)
	if err != nil {
		return Variant{}, false
	}
	for _, component := range listed {
		if component.ID == id {
			for _, v := range component.Variants {
				if v.Artifact != nil {
					return v, true
				}
			}
		}
	}
	return Variant{}, false
}

func (c Catalog) AssistComponents(platform string) ([]string, error) {
	listed, err := c.List(platform)
	if err != nil {
		return nil, err
	}
	var result []string
	for _, item := range listed {
		if item.Assist {
			result = append(result, item.ID)
		}
	}
	return result, nil
}

func ValidateSelection(ids []string) error {
	seen := map[string]bool{}
	for _, id := range ids {
		switch id {
		case OpenSSH, Tailscale, SSHHardening, Firewall, Telemetry:
			if !seen[id] {
				seen[id] = true
				continue
			}
		}
		return errors.New("unknown, duplicate or non-installable component")
	}
	return nil
}
