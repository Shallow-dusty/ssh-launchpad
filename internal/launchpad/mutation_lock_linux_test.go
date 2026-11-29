package launchpad

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func fixtureMutationLock(dir string) func() (func(), error) {
	return func() (func(), error) { return acquireLinuxMutationLock(dir, uint32(os.Geteuid())) }
}

func privateLockFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLinuxMutationLockRetainsPrivateInode(t *testing.T) {
	dir := privateLockFixture(t)
	acquire := fixtureMutationLock(dir)
	path := filepath.Join(dir, "ssh-launchpad-mutation.lock")
	var before os.FileInfo
	for i := 0; i < 2; i++ {
		release, err := acquire()
		if err != nil {
			t.Fatal(err)
		}
		_, conflict := acquire()
		release()
		if !errors.Is(conflict, errMutationBusy) {
			t.Fatalf("expected contention, got %v", conflict)
		}
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
			t.Fatalf("unexpected lock mode: %v", info.Mode())
		}
		if before != nil && !os.SameFile(before, info) {
			t.Fatal("release replaced lock inode")
		}
		before = info
	}
}

func TestLinuxMutationLockContentionAcrossProcesses(t *testing.T) {
	const fixtureEnv = "LAUNCHPAD_TEST_FLOCK_DIRECTORY"
	if dir := os.Getenv(fixtureEnv); dir != "" {
		release, err := fixtureMutationLock(dir)()
		if err == nil {
			release()
		}
		if !errors.Is(err, errMutationBusy) {
			t.Fatalf("child did not observe contention: %v", err)
		}
		return
	}
	dir := privateLockFixture(t)
	release, err := fixtureMutationLock(dir)()
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "-test.run=^TestLinuxMutationLockContentionAcrossProcesses$")
	cmd.Env = []string{fixtureEnv + "=" + dir}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("lock check in child: %v\n%s", err, out)
	}
}

func TestLinuxMutationLockRejectsUnsafeState(t *testing.T) {
	for _, state := range []string{"writable directory", "directory symlink", "wrong directory owner", "file symlink", "FIFO", "writable file", "hard link"} {
		t.Run(state, func(t *testing.T) {
			dir := privateLockFixture(t)
			path := filepath.Join(dir, "ssh-launchpad-mutation.lock")
			owner := uint32(os.Geteuid())
			var err error
			switch state {
			case "writable directory":
				err = os.Chmod(dir, 0o777)
			case "directory symlink":
				link := filepath.Join(t.TempDir(), "link")
				err = os.Symlink(dir, link)
				dir = link
			case "wrong directory owner":
				owner ^= 1
			case "file symlink":
				err = os.Symlink(filepath.Join(dir, "missing"), path)
			case "FIFO":
				err = unix.Mkfifo(path, 0o600)
			case "writable file":
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				err = os.Chmod(path, 0o622)
			case "hard link":
				original := filepath.Join(dir, "original")
				if err := os.WriteFile(original, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				err = os.Link(original, path)
			}
			if err != nil {
				t.Fatal(err)
			}
			release, err := acquireLinuxMutationLock(dir, owner)
			if err == nil {
				release()
				t.Fatal("accepted unsafe lock state")
			}
			if errors.Is(err, errMutationBusy) {
				t.Fatalf("unsafe state reported as contention: %v", err)
			}
		})
	}
}
