//go:build !linux && !windows

package launchpad

import "golang.org/x/sys/unix"

func acquireSystemMutationLock() (func(), error) {
	return acquireUnixMutationLockAt("/tmp/ssh-launchpad-mutation.lock")
}

func acquireUnixMutationLockAt(path string) (func(), error) {
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0o644)
	if err != nil {
		return nil, err
	}
	return lockMutationFile(fd, nil)
}
