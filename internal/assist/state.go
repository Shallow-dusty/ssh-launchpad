package assist

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

const maxStateBytes = 1 << 20

func DefaultStateDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "ssh-launchpad", "sessions"), nil
}

func statePath(root, id, side string) (string, error) {
	if !ticket.ValidSessionID(id) || (side != "host" && side != "guest") {
		return "", errors.New("invalid local session ID")
	}
	if root == "" {
		var err error
		root, err = DefaultStateDir()
		if err != nil {
			return "", err
		}
	}
	return filepath.Join(root, side, id+".json"), nil
}

func writeState(path string, data any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return errors.New("session information requires a private state directory")
	}
	if existing, err := os.Lstat(path); !os.IsNotExist(err) && (err != nil || !existing.Mode().IsRegular()) {
		return errors.New("session information target is not a regular file")
	}
	f, err := os.CreateTemp(dir, ".state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func readState(path string, data any) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxStateBytes ||
		(runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		return errors.New("session information requires a private regular file")
	}
	// #nosec G304 -- local user state keyed by validated session ID.
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return errors.New("session state changed during opening")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxStateBytes+1))
	if err != nil || len(raw) > maxStateBytes || json.Unmarshal(raw, data) != nil {
		return errors.New("invalid local session state")
	}
	return nil
}

func ensureHTTPSOrigin(value string) (string, error) {
	base, err := ticket.ParseHubURL(strings.TrimSpace(value))
	if err != nil {
		return "", err
	}
	return base.String(), nil
}
