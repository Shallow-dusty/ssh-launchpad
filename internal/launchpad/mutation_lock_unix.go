//go:build !windows

package launchpad

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

func lockMutationFile(fd int, validate func(unix.Stat_t) bool) (func(), error) {
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("inspect system mutation lock file: %w", err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || (validate != nil && !validate(st)) {
		_ = unix.Close(fd)
		return nil, errors.New("unsafe system mutation lock file: unexpected type, owner, permissions or link count")
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = unix.Close(fd)
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errMutationBusy
		}
		return nil, fmt.Errorf("acquire system mutation lock: %w", err)
	}
	return func() { _ = unix.Close(fd) }, nil
}
