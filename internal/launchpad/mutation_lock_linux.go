package launchpad

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func acquireSystemMutationLock() (func(), error) {
	if os.Geteuid() != 0 {
		return nil, errMutationNeedsRoot
	}
	return acquireLinuxMutationLock("/run", 0)
}

// Pin the trusted directory and acquire the persistent inode without following
// symlinks. Never unlink on release: another process may already have it open.
// owner is always root in production; fixtures supply their effective UID.
func acquireLinuxMutationLock(dir string, owner uint32) (func(), error) {
	const name = "ssh-launchpad-mutation.lock"
	parent, err := unix.Open(dir, unix.O_DIRECTORY|unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open system mutation lock directory %s: %w", dir, err)
	}
	defer unix.Close(parent)
	var st unix.Stat_t
	if err := unix.Fstat(parent, &st); err != nil {
		return nil, fmt.Errorf("inspect system mutation lock directory: %w", err)
	}
	if st.Uid != owner || st.Mode&0o022 != 0 {
		return nil, fmt.Errorf("unsafe system mutation lock directory %s: unexpected owner or writable by other users", dir)
	}
	// O_NONBLOCK prevents an unexpected FIFO from hanging before validation.
	const flags = unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
	fd, err := unix.Openat(parent, name, flags, 0)
	if err == unix.ENOENT {
		fd, err = unix.Openat(parent, name, flags|unix.O_CREAT|unix.O_EXCL, 0o600)
		if err == unix.EEXIST {
			fd, err = unix.Openat(parent, name, flags, 0)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("open system mutation lock in %s: %w", dir, err)
	}
	return lockMutationFile(fd, func(st unix.Stat_t) bool {
		return st.Uid == owner && st.Nlink == 1 && st.Mode&0o7077 == 0
	})
}
