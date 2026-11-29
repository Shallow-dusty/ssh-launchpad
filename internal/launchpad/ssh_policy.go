package launchpad

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// errSSHPolicyNotInitialized marks a missing top-level policy file on a
// platform whose adapter can recreate the stock default. A fresh Windows
// capability install ships no sshd_config: the file materializes only when
// sshd first starts. Treating that documented intermediate state as a hard
// probe failure dead-ends the phased flow before the config action runs.
var errSSHPolicyNotInitialized = errors.New("SSH policy file does not exist yet")

var errExternalKeysCommand = errors.New("external AuthorizedKeysCommand")

const (
	windowsTargetMatchBegin = "# BEGIN SSH-LAUNCHPAD TARGET"
	windowsTargetMatchEnd   = "# END SSH-LAUNCHPAD TARGET"
	macDropInName           = "99-ssh-launchpad.conf"
)

type sshPolicyEvidence struct {
	macDropInIncluded  bool
	windowsStockAdmin  bool
	windowsAdminTarget string
}

// Inspect independently of sshd -T to recognize the few supported Match
// blocks. Unknown conditional policy fails closed.
func inspectSSHPolicy(path string, platform Platform) error {
	_, err := readSSHPolicyEvidence(path, platform)
	return err
}

func readSSHPolicyEvidence(path string, platform Platform) (sshPolicyEvidence, error) {
	var evidence sshPolicyEvidence
	if _, err := os.Stat(path); os.IsNotExist(err) && platform == PlatformWindows {
		return evidence, errSSHPolicyNotInitialized
	}
	if err := inspectSSHFile(path, filepath.Dir(path), platform, map[string]bool{}, false, 0, &evidence); err != nil {
		return evidence, err
	}
	if platform == PlatformMacOS && !evidence.macDropInIncluded {
		return evidence, fmt.Errorf("macOS sshd_config must include %s before SSH Launchpad can manage its drop-in", filepath.Join(filepath.Dir(path), "sshd_config.d", "*"))
	}
	return evidence, nil
}

func inspectSSHFile(path, baseDir string, platform Platform, seen map[string]bool, included bool, depth int, evidence *sshPolicyEvidence) error {
	path = filepath.Clean(path)
	if depth > 16 || seen[path] {
		return fmt.Errorf("recursive SSH Include: %s", path)
	}
	seen[path] = true
	defer delete(seen, path)
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("read SSH policy: %w", err)
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	adminMatch := false
	managedMatch := 0
	unsupportedMatch := func() error {
		return fmt.Errorf("unsupported SSH Match policy in %s; review connection-specific authentication before Apply", path)
	}
	for scanner.Scan() {
		raw := strings.TrimSpace(scanner.Text())
		switch managedMatch {
		case 1:
			name, ok := strings.CutPrefix(raw, `Match User "`)
			name, closed := strings.CutSuffix(name, `"`)
			if !ok || !closed || !validWindowsMatchUser(name) || windowsMatchUser(name) != name {
				return unsupportedMatch()
			}
			evidence.windowsAdminTarget = name
			managedMatch++
			continue
		case 2:
			if raw != "AuthorizedKeysFile .ssh/authorized_keys" {
				return unsupportedMatch()
			}
			managedMatch++
			continue
		case 3:
			if raw != windowsTargetMatchEnd {
				return unsupportedMatch()
			}
			managedMatch++
			continue
		}
		if raw == windowsTargetMatchBegin {
			if platform != PlatformWindows || included || adminMatch || managedMatch != 0 {
				return unsupportedMatch()
			}
			managedMatch++
			continue
		}
		line := strings.Replace(strings.SplitN(raw, "#", 2)[0], "=", " ", 1)
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		key := strings.ToLower(fields[0])
		if key == "match" {
			if platform == PlatformWindows && !included && !adminMatch && len(fields) == 3 && strings.EqualFold(fields[1], "group") && strings.EqualFold(fields[2], "administrators") {
				adminMatch = true
				continue
			}
			return unsupportedMatch()
		}
		if adminMatch {
			if !evidence.windowsStockAdmin && key == "authorizedkeysfile" && len(fields) == 2 && strings.EqualFold(strings.ReplaceAll(fields[1], `\`, "/"), "__PROGRAMDATA__/ssh/administrators_authorized_keys") {
				evidence.windowsStockAdmin = true
				continue
			}
			return unsupportedMatch()
		}
		if managedMatch != 0 {
			return unsupportedMatch()
		}
		if key == "authorizedkeyscommand" && (len(fields) != 2 || !strings.EqualFold(fields[1], "none")) {
			return fmt.Errorf("%w in %s can grant access outside the managed key file; review with the host administrator before using this profile", errExternalKeysCommand, path)
		}
		if key == "port" && included {
			return fmt.Errorf("SSH Port in Include %s requires manual consolidation into sshd_config", path)
		}
		if key == "listenaddress" {
			return fmt.Errorf("custom SSH ListenAddress in %s requires manual verification of all listening endpoints", path)
		}
		if key != "include" {
			continue
		}
		if len(fields) < 2 {
			return fmt.Errorf("empty SSH Include in %s", path)
		}
		for _, pattern := range fields[1:] {
			if strings.ContainsAny(pattern, "\"'%") {
				return fmt.Errorf("unsupported quoted/tokenized SSH Include in %s", path)
			}
			if !filepath.IsAbs(pattern) {
				pattern = filepath.Join(baseDir, pattern)
			}
			if platform == PlatformMacOS && !included && filepath.Clean(pattern) == filepath.Join(baseDir, "sshd_config.d", "*") {
				evidence.macDropInIncluded = true
			}
			paths, err := filepath.Glob(pattern)
			if err != nil {
				return err
			}
			for _, child := range paths {
				if err := inspectSSHFile(child, baseDir, platform, seen, true, depth+1, evidence); err != nil {
					return err
				}
			}
		}
	}
	if (adminMatch || managedMatch != 0) && !evidence.windowsStockAdmin {
		return unsupportedMatch()
	}
	return scanner.Err()
}

func sshConfigPath(platform Platform) string {
	if platform == PlatformWindows {
		return filepath.Join(programDataDir(), "ssh", "sshd_config")
	}
	return "/etc/ssh/sshd_config"
}

func parseConfiguredSSHPorts(out []byte) []int {
	var ports []int
	for _, line := range strings.Split(string(out), "\n") {
		if p := parseConfiguredSSHPort([]byte(line)); p > 0 && !containsInt(ports, p) {
			ports = append(ports, p)
		}
	}
	return ports
}
