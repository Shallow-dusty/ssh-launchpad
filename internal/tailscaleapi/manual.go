package tailscaleapi

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"time"
)

const maxCredentialFile = 32 << 10

type KeyProvider interface {
	Issue(context.Context, string, time.Duration) (string, error)
}

type Manual struct {
	Path  string
	Stdin io.Reader
	Key   string // Only loaded from a private controller config.
}

func (m Manual) Issue(_ context.Context, _ string, _ time.Duration) (string, error) {
	if m.Path != "" && m.Stdin != nil {
		return "", errors.New("choose either the auth-key file or stdin")
	}
	key := m.Key
	switch {
	case m.Path != "":
		data, err := ReadPrivateFile(m.Path)
		if err != nil {
			return "", err
		}
		key = string(data)
	case m.Stdin != nil:
		data, err := io.ReadAll(io.LimitReader(m.Stdin, maxCredentialFile+1))
		if err != nil || len(data) > maxCredentialFile {
			return "", errors.New("unable to read an auth key from stdin")
		}
		key = string(data)
	}
	return validateAuthKey(key)
}

func validateAuthKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	if !strings.HasPrefix(key, "tskey-auth-") || len(key) <= len("tskey-auth-") || len(key) > 4096 ||
		strings.ContainsAny(key, " \t\r\n\x00") {
		return "", errors.New("expected a single Tailscale auth key")
	}
	return key, nil
}

func ReadPrivateFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, os.ErrNotExist
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxCredentialFile ||
		(runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		return nil, errors.New("credentials must be a regular private file (0600 on Unix)")
	}
	if err := checkWindowsPrivateFile(path); err != nil {
		return nil, err
	}
	// #nosec G304 -- selected by the local controller and checked against the opened file identity below.
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open private credentials file")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("private credentials file changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxCredentialFile+1))
	if err != nil || len(data) > maxCredentialFile {
		return nil, errors.New("cannot read private credentials file")
	}
	return data, nil
}
