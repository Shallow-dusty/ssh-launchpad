//go:build !linux && !windows

package launchpad

import "path/filepath"

func fixtureMutationLock(dir string) func() (func(), error) {
	return func() (func(), error) {
		return acquireUnixMutationLockAt(filepath.Join(dir, "mutation.lock"))
	}
}
