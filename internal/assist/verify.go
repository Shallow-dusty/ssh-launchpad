package assist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
	"github.com/Shallow-dusty/ssh-launchpad/internal/tailscaleapi"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

func parseConnection(raw []byte) (launchpad.ConnectionInfo, error) {
	var got launchpad.ConnectionInfo
	if json.Unmarshal(raw, &got) != nil || len(got.HostKeys) < 1 || len(got.HostKeys) > 16 || !tailscaleapi.IsTailnetIP(got.Address) {
		return launchpad.ConnectionInfo{}, errors.New("invalid private connection artifact")
	}
	for _, item := range got.HostKeys {
		if launchpad.ValidatePublicKey(item.PublicKey) != nil {
			return launchpad.ConnectionInfo{}, errors.New("connection artifact includes an invalid host key")
		}
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(item.PublicKey))
		if err != nil || key.Type() != item.Algorithm || ssh.FingerprintSHA256(key) != item.Fingerprint {
			return launchpad.ConnectionInfo{}, errors.New("connection host key and SHA-256 fingerprint disagree")
		}
	}
	return launchpad.FormatConnectionInfo(got.User, got.Address, got.Port, got.HostKeys)
}

func VerifySSH(ctx context.Context, info launchpad.ConnectionInfo, identityFile string, runner launchpad.CommandRunner) error {
	raw, err := json.Marshal(info)
	if err != nil {
		return err
	}
	info, err = parseConnection(raw)
	if err != nil {
		return err
	}
	if strings.TrimSpace(identityFile) == "" || strings.ContainsAny(identityFile, "\r\n\x00") {
		return errors.New("select a private identity file for verification")
	}
	identityFile, err = filepath.Abs(identityFile)
	if err != nil {
		return err
	}
	// #nosec G703 -- explicit controller-owned private-key path, never read from connection artifacts.
	meta, err := os.Lstat(identityFile)
	if err != nil || !meta.Mode().IsRegular() {
		return errors.New("SSH identity file must be a local regular file")
	}
	dir, err := os.MkdirTemp("", "ssh-launchpad-verify-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	knownFile, configFile, emptyFile := filepath.Join(dir, "known_hosts"), filepath.Join(dir, "ssh_config"), filepath.Join(dir, "empty")
	knownName := knownhosts.Normalize(net.JoinHostPort(info.Address, strconv.Itoa(info.Port)))
	var lines bytes.Buffer
	for _, item := range info.HostKeys {
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(item.PublicKey))
		if err != nil {
			return errors.New("invalid pinned SSH host key")
		}
		fmt.Fprintln(&lines, knownhosts.Line([]string{knownName}, key))
	}
	if err := os.WriteFile(knownFile, lines.Bytes(), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(emptyFile, nil, 0o600); err != nil {
		return err
	}
	config := fmt.Sprintf("Host ssh-launchpad-verify\n    HostName %s\n    Port %d\n    User \"%s\"\n    BatchMode yes\n    IdentitiesOnly yes\n    StrictHostKeyChecking yes\n    UpdateHostKeys no\n    PasswordAuthentication no\n    KbdInteractiveAuthentication no\n    ConnectTimeout 8\n    UserKnownHostsFile %s\n    GlobalKnownHostsFile %s\n    IdentityFile %s\n",
		info.Address, info.Port, info.User, sshPath(knownFile), sshPath(emptyFile), sshPath(identityFile))
	if err := os.WriteFile(configFile, []byte(config), 0o600); err != nil {
		return err
	}
	if runner == nil {
		runner = launchpad.OSCommandRunner{}
	}
	probe, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := []string{"ssh", "-F", configFile, "-n", "-T", "ssh-launchpad-verify", "exit 0"}
	if err := runner.Run(probe, cmd, io.Discard); err != nil {
		return errors.New("SSH verification failed against the pinned host key and selected identity")
	}
	return nil
}

func sshPath(path string) string {
	// OpenSSH performs % token expansion on these config fields.
	return strconv.Quote(strings.ReplaceAll(strings.ReplaceAll(filepath.ToSlash(path), "%", "%%"), "$", "$$"))
}
