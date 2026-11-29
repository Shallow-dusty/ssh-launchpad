//go:build !windows

package launchpad

import (
	"errors"
	"os"
	"syscall"
)

func preserveKeyPermissions(dst *os.File, original os.FileInfo) error {
	stat, ok := original.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("authorized_keys ownership is unavailable")
	}
	if os.Geteuid() == 0 {
		if err := dst.Chown(int(stat.Uid), int(stat.Gid)); err != nil {
			return err
		}
	}
	return dst.Chmod(original.Mode().Perm())
}

func replaceKeyFile(root *os.Root, temp, target string) error { return root.Rename(temp, target) }
