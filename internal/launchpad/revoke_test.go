package launchpad

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRevokePreservesLaterSSHPolicyAndRetryPreimage(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sshd_config")
	manifestDir := filepath.Join(root, "protected", "manifests")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	executor := Executor{ManifestDir: manifestDir,
		AdministratorCheck: func(context.Context, Platform) bool { return true },
		Runner: regressionRunner(func(_ context.Context, cmd []string, _ io.Writer) error {
			calls++
			if cmd[0] != "fixture-rollback" {
				return errors.New("unexpected fixture argv")
			}
			write("original")
			return nil
		})}
	write("original")
	id := "fixture-revoke"
	tracker, err := executor.beginSession(id, Plan{
		Platform: PlatformLinux, Session: &PlanSession{ID: id, TargetUser: "fixture"},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	step, err := tracker.begin(Action{ID: "configuration", Operation: "configure_sshd",
		Params: map[string]string{"configPath": path}, RollbackCommand: []string{"fixture-rollback"}})
	if err != nil {
		t.Fatal(err)
	}
	write("managed")
	if err := tracker.finish(step, TransportState{}); err != nil {
		t.Fatal(err)
	}
	write("later user edit")
	report, err := executor.Revoke(context.Background(), id, RevokeOptions{Confirmed: true})
	if err == nil || report.ReasonCode != ReasonRevokeFailed || calls != 0 {
		t.Fatalf("later policy was overwritten: %+v %v", report, err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "later user edit" {
		t.Fatal("manual policy edit did not survive")
	}
	write("managed")
	report, err = executor.Revoke(context.Background(), id, RevokeOptions{Confirmed: true})
	if err != nil || !report.Success || calls != 1 {
		t.Fatalf("retry did not reconcile exact preimage: %+v %v", report, err)
	}
	before, err := os.ReadFile(tracker.path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tracker.path, []byte(strings.Replace(string(before), "fixture", "tampered", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readSessionManifest(tracker.path); err == nil {
		t.Fatal("accepted corrupt session digest")
	}
}

func TestRevokeBlocksOnForwardedOrCurrentSSHEvidence(t *testing.T) {
	for _, forwarded := range []bool{true, false} {
		name := "current session"
		if forwarded {
			name = "forwarded FromSSH after environment reset"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("SSH_CLIENT", "")
			t.Setenv("SSH_CONNECTION", "")
			t.Setenv("SSH_TTY", "")
			if !forwarded {
				t.Setenv("SSH_TTY", "/dev/pts/0")
			}
			e := Executor{AdministratorCheck: func(context.Context, Platform) bool { return true },
				MutationLock: func() (func(), error) { t.Fatal("revoke reached mutation lock"); return nil, nil }}
			for _, allow := range []bool{false, true} {
				report, err := e.Revoke(context.Background(), "fixture", RevokeOptions{Confirmed: true, FromSSH: forwarded, AllowSelfCut: allow})
				if err == nil || report.ExitCode != ExitSelfCutBlocked || report.ReasonCode != ReasonSelfCutBlocked {
					t.Fatalf("unsafe revoke was not blocked: %+v %v", report, err)
				}
			}
		})
	}
}

func TestRemoveOnlyExactSessionKeyComment(t *testing.T) {
	key := strings.Fields(syntaxTestPublicKey)
	marker := keyMarker("fixture")
	values := []string{
		"# " + marker,
		key[0] + " " + key[1] + " " + marker + "x",
		`command="fixture" ` + key[0] + " " + key[1] + " " + marker,
	}
	text := strings.Join(values, "\r\n") + "\r\n" + key[0] + " " + key[1] + " " + marker + "\r\n" + "keep the last line"
	expect := strings.Join(values, "\r\n") + "\r\nkeep the last line"
	if result := string(removeMarkedKeyLines([]byte(text), marker)); result != expect {
		t.Fatalf("unexpected key revocation: %q", result)
	}
}
