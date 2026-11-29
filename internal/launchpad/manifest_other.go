//go:build !windows

package launchpad

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

func ensureManifestDirectory(dir string, system bool) error {
	for _, path := range []string{filepath.Dir(dir), dir} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
			return errors.New("session state must be a private non-symlink directory")
		}
		if system {
			if owner, ok := info.Sys().(*syscall.Stat_t); !ok || owner.Uid != 0 {
				return errors.New("session state must be owned by root")
			}
		}
	}
	return nil
}
