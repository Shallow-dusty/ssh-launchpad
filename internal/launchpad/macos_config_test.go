//go:build !windows

package launchpad

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMacOSDropInRequiresIncludeAndRestoresPriorPolicy(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "sshd_config")
	included := filepath.Join(dir, "sshd_config.d")
	dropIn := filepath.Join(included, macDropInName)
	sshd := filepath.Join(dir, "sshd")
	p := DefaultProfile()
	p.Exposure.FirewallPolicy = FirewallNone
	put := func(path, value string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(value), mode); err != nil {
			t.Fatal(err)
		}
	}
	assertText := func(path, expected string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil || string(data) != expected {
			t.Fatalf("expected exact contents at %s: %q %v", path, data, err)
		}
	}
	run := func(args []string) ([]byte, error) {
		t.Helper()
		if len(args) != 3 || args[0] != "/bin/sh" || args[1] != "-c" || !strings.Contains(args[2], dir) {
			t.Fatal("test attempted to run an unscoped command")
		}
		return exec.Command(args[0], args[1:]...).CombinedOutput()
	}
	const untouched = "# top-level policy from the operating system\n"
	put(config, untouched, 0o640)
	put(sshd, "#!/bin/sh\nexit 0\n", 0o700)
	apply, _ := macOSDropInCommands(config, p, sshd)
	if _, err := run(apply); err == nil {
		t.Fatal("mutated without a supported Include")
	}
	if _, err := os.Stat(included); !os.IsNotExist(err) {
		t.Fatalf("preflight changed the fixture: %v", err)
	}
	assertText(config, untouched)

	top := untouched + "Include " + included + "/*\n"
	put(config, top, 0o640)
	if err := inspectSSHPolicy(config, PlatformMacOS); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(included, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, prior := range []bool{false, true} {
		before := macDropInHeader + "\n# previous tool configuration\n"
		if prior {
			put(dropIn, before, 0o640)
		}
		put(sshd, "#!/bin/sh\n[ \"$1\" != -t ] || exit 17\nexit 0\n", 0o700)
		apply, _ = macOSDropInCommands(config, p, sshd)
		if _, err := run(apply); err == nil {
			t.Fatal("sshd -t failure got lost")
		}
		if prior {
			assertText(dropIn, before)
		} else if _, err := os.Stat(dropIn); !os.IsNotExist(err) {
			t.Fatalf("validation failure did not remove the new drop-in: %v", err)
		}
		assertText(config, top)
	}

	put(sshd, "#!/bin/sh\nif [ \"$1\" = -T ]; then printf '%s\\n' 'port 22' 'passwordauthentication yes' 'kbdinteractiveauthentication no' 'pubkeyauthentication yes'; fi\n", 0o700)
	apply, _ = macOSDropInCommands(config, p, sshd)
	if _, err := run(apply); err == nil {
		t.Fatal("an earlier overriding sshd rule was accepted")
	}
	assertText(dropIn, macDropInHeader+"\n# previous tool configuration\n")

	put(sshd, "#!/bin/sh\nif [ \"$1\" = -T ]; then printf '%s\\n' 'port 22' 'passwordauthentication no' 'kbdinteractiveauthentication no' 'pubkeyauthentication yes'; fi\n", 0o700)
	apply, rollback := macOSDropInCommands(config, p, sshd)
	if out, err := run(apply); err != nil {
		t.Fatalf("valid drop-in rejected: %s %v", out, err)
	}
	assertText(dropIn, macDropInHeader+"\nPasswordAuthentication no\nKbdInteractiveAuthentication no\nPubkeyAuthentication yes\n")
	if entries, err := os.ReadDir(included); err != nil || len(entries) != 1 {
		t.Fatalf("backup or marker leaked into the sshd Include glob: %v %v", entries, err)
	}
	if out, err := run(rollback); err != nil {
		t.Fatalf("rollback failed: %s %v", out, err)
	}
	assertText(dropIn, macDropInHeader+"\n# previous tool configuration\n")
	assertText(config, top)
}
