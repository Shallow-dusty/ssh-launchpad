//go:build !windows

package launchpad

import (
	"os"
	"testing"
)

// Internal executor fixtures use a real flock in a private temp directory,
// never the host-wide mutation lock or root permissions.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "launchpad-lock-test-")
	if err != nil {
		panic(err)
	}
	acquireMutationLock = fixtureMutationLock(dir)
	code := m.Run()
	if err := os.RemoveAll(dir); err != nil {
		panic(err)
	}
	os.Exit(code)
}
