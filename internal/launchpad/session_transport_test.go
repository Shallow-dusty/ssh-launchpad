package launchpad

import (
	"context"
	"os"
	"testing"
)

func TestSessionTransportSudoEvidenceBlocksRiskyPlan(t *testing.T) {
	profile := DefaultProfile()
	profile.SSH.Port = 2222
	snapshot := healthySnapshot(PlatformLinux)
	snapshot.selinuxValidatedPort = profile.SSH.Port
	snapshot.SessionTransport = sessionTransport(func(string) string { return "" }, true, 30, func(pid int) (string, error) {
		switch pid {
		case 30:
			return "30 (sudo) S 20", nil
		case 20:
			return "20 (sshd-session) S 1", nil
		default:
			return "", os.ErrNotExist
		}
	})
	plan := (Planner{}).Build(profile, snapshot)
	if !plan.SelfCutDetected {
		t.Fatalf("sudo SSH ancestry did not flag a risky port change: %+v", plan)
	}
	e := Executor{MutationLock: func() (func(), error) { t.Fatal("self-cut reached mutation lock"); return nil, nil }}
	report, err := e.Apply(context.Background(), profile, plan, ApplyOptions{Confirmed: true})
	if err == nil || report.ExitCode != ExitSelfCutBlocked {
		t.Fatalf("expected self-cut refusal: %+v %v", report, err)
	}
}

func TestSessionTransportWithSudoAndStrippedSSHEnvironment(t *testing.T) {
	sudo := map[string]string{"SUDO_UID": "1000", "SUDO_COMMAND": "/usr/bin/ssh-launchpad"}
	for _, tc := range []struct {
		name  string
		env   map[string]string
		linux bool
		end   string
		want  string
	}{
		{"sudo OpenSSH", sudo, true, "10 (sshd) S 1", "ssh"},
		{"sudo split OpenSSH", sudo, true, "10 (sshd-session) S 1", "ssh"},
		{"sudo Dropbear", sudo, true, "10 (dropbear) S 1", "ssh"},
		{"sudo Tailscale SSH", sudo, true, "10 (tailscaled) S 1", "ssh"},
		{"sudo local", sudo, true, "10 (login) S 1", "local"},
		{"sudo unreadable ancestry", sudo, true, "", "ssh"},
		{"sudo malformed ancestry", sudo, true, "10 (login) S ?", "ssh"},
		{"sudo cyclic ancestry", sudo, true, "10 (login) S 20", "ssh"},
		{"no SSH or sudo env", nil, true, "10 (sshd) S 1", "ssh"},
		{"SSH_TTY", map[string]string{"SSH_TTY": "/dev/pts/0"}, false, "", "ssh"},
		{"Windows Terminal", map[string]string{"WT_SESSION": "terminal"}, false, "", "terminal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stats := map[int]string{30: "30 (sudo) S 20", 20: "20 (shell ) with spaces) S 10", 10: tc.end}
			got := sessionTransport(func(key string) string { return tc.env[key] }, tc.linux, 30, func(pid int) (string, error) {
				if !tc.linux {
					t.Fatal("read /proc on a non-Linux platform")
				}
				if stat := stats[pid]; stat != "" {
					return stat, nil
				}
				return "", os.ErrPermission
			})
			if got != tc.want {
				t.Fatalf("transport = %q, want %q", got, tc.want)
			}
		})
	}
}
