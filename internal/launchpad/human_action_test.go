package launchpad

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNonInteractiveElevationWall(t *testing.T) {
	for _, tc := range []struct {
		platform Platform
		code     HumanActionCode
	}{
		{PlatformWindows, WindowsUACRequired},
		{PlatformLinux, UnixSudoRequired},
		{PlatformMacOS, UnixSudoRequired},
	} {
		executor := Executor{AdministratorCheck: func(context.Context, Platform) bool { return false },
			Runner: regressionRunner(func(context.Context, []string, io.Writer) error {
				t.Fatal("permission wall attempted a system-changing operation")
				return nil
			})}
		p := DefaultProfile()
		plan := Plan{Platform: tc.platform, Actions: []Action{{ID: "fixture", Mutating: true, RequiresElevation: true, Command: []string{"noop"}}}}
		options := ApplyOptions{Confirmed: true, NonInteractive: true, SessionID: "mock-session", JournalDir: t.TempDir()}
		report, err := executor.Apply(context.Background(), p, plan, options)
		if err == nil || report.ExitCode != ExitNeedsHumanAction || report.ReasonCode != ReasonNeedsHumanAction ||
			report.HumanAction == nil || report.HumanAction.Code != tc.code || !strings.Contains(report.HumanAction.ResumeCommand, "mock-session") ||
			report.JournalPath != "" {
			t.Fatalf("wrong no-prompt permission result: %+v %v", report, err)
		}
		options.NonInteractive = false
		report, err = executor.Apply(context.Background(), p, plan, options)
		if err == nil || report.ExitCode != ExitNeedsElevation {
			t.Fatalf("legacy routing to elevation changed: %+v %v", report, err)
		}
	}
}

func TestMacOSRemoteLoginTCCPauseAndWait(t *testing.T) {
	for _, wait := range []bool{false, true} {
		var commands []string
		ready := false
		executor := Executor{
			AdministratorCheck: func(context.Context, Platform) bool { return true },
			RemoteLoginReady:   func(context.Context) bool { return ready },
			Delay: func(_ context.Context, d time.Duration) error {
				if d != 2*time.Second {
					t.Fatal("expected two-second progress polls")
				}
				ready = true
				return nil
			},
			Runner: regressionRunner(func(ctx context.Context, command []string, _ io.Writer) error {
				text := strings.Join(command, " ")
				commands = append(commands, text)
				if text == "systemsetup -setremotelogin on" {
					if _, ok := ctx.Deadline(); !ok {
						t.Fatal("Remote Login command has no timeout")
					}
					return errors.New("macOS requires Full Disk Access")
				}
				return nil
			}),
		}
		plan := Plan{Platform: PlatformMacOS, Actions: []Action{
			{ID: "harden", Operation: "configure_sshd", Mutating: true, RequiresElevation: true, Reversible: true, Command: []string{"fixture-harden"}, RollbackCommand: []string{"fixture-revert"}},
			{ID: "remote-login", Operation: "enable_sshd", Mutating: true, RequiresElevation: true, Reversible: true,
				Command: []string{"systemsetup", "-setremotelogin", "on"}, RollbackCommand: []string{"fixture-stop"}},
			{ID: "continued", Operation: "complete", Mutating: true, Command: []string{"fixture-continue"}},
		}}
		options := ApplyOptions{Confirmed: true, SessionID: "mac-fixture", JournalDir: t.TempDir(), AutoRollback: true}
		if wait {
			options.WaitHuman = 3 * time.Second
		}
		report, err := executor.Apply(context.Background(), DefaultProfile(), plan, options)
		if !strings.Contains(strings.Join(commands, "\n"), macSharingSettings) || slices.Contains(commands, "fixture-revert") {
			t.Fatalf("Settings not opened or hardened policy discarded: %v", commands)
		}
		if wait {
			if err != nil || !report.Success || !slices.Contains(commands, "fixture-continue") {
				t.Fatalf("enabled Remote Login did not resume: %+v %v", report, err)
			}
			continue
		}
		if err == nil || report.ExitCode != ExitNeedsHumanAction || report.HumanAction == nil ||
			report.HumanAction.Code != MacOSRemoteLoginTCC || report.HumanAction.AutoOpenedTarget != macSharingSettings ||
			report.HumanAction.PollCondition != "tcp_listen_127.0.0.1:22" || slices.Contains(commands, "fixture-continue") {
			t.Fatalf("TCC wall returned wrong structured result or did not stop: %+v %v", report, err)
		}
		journal, _, err := readJournal(report.JournalPath, "")
		if err != nil || journal.Status != "waiting-human-action" || !resultAttempted(journal.Results, "remote-login") {
			t.Fatalf("paused Apply lost recovery journal: %+v %v", journal, err)
		}
	}
}

func TestMacOSTailscaleApprovalPauseAndWait(t *testing.T) {
	for _, wait := range []bool{false, true} {
		p := DefaultProfile()
		p.Transport.AuthKey = "tskey-auth-" + "vpn-test-only"
		action := authenticateTailscaleAction(Snapshot{Platform: PlatformMacOS})
		executor := Executor{
			Delay: func(context.Context, time.Duration) error { return nil },
			Runner: regressionRunner(func(ctx context.Context, invocation []string, writer io.Writer) error {
				switch {
				case slices.Contains(invocation, "up"):
					if _, ok := ctx.Deadline(); !ok {
						t.Fatal("Tailscale up has no timeout")
					}
					_, _ = io.WriteString(writer, "up timed out waiting for OS approval "+p.Transport.AuthKey)
					return errors.New("timeout")
				case slices.Contains(invocation, "/usr/bin/systemextensionsctl"):
					_, _ = io.WriteString(writer, "fixture.Tailscale [activated waiting for user]")
				case slices.Contains(invocation, "status"):
					_, _ = io.WriteString(writer, `{"BackendState":"Running"}`)
				default:
					t.Fatalf("unexpected command: %v", invocation)
				}
				return nil
			}),
		}
		options := ApplyOptions{Confirmed: true, JournalDir: t.TempDir(), SessionID: "vpn-fixture"}
		if wait {
			options.WaitHuman = 3 * time.Second
		}
		report, err := executor.Apply(context.Background(), p, Plan{Platform: PlatformMacOS, Actions: []Action{action}}, options)
		if wait {
			if err != nil || !report.Success {
				t.Fatalf("Running backend did not resume: %+v %v", report, err)
			}
		} else if err == nil || report.HumanAction == nil || report.HumanAction.Code != MacOSTailscaleApproval ||
			report.ExitCode != ExitNeedsHumanAction || report.HumanAction.PollCondition != "tailscale_backend_running" {
			t.Fatalf("VPN permission wall missing: %+v %v", report, err)
		}
		journal, err := os.ReadFile(report.JournalPath)
		if err != nil || strings.Contains(string(journal), p.Transport.AuthKey) {
			t.Fatal("auth key escaped into the pause journal")
		}
	}
}
