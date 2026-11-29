package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/Shallow-dusty/ssh-launchpad/internal/assist"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

type unreadCode struct{ t *testing.T }

func (r unreadCode) Read([]byte) (int, error) {
	r.t.Fatal("must check elevation before reading the one-use code")
	return 0, io.EOF
}

func TestFreshLinuxDryRunChecksElevationBeforeRedeem(t *testing.T) {
	var out bytes.Buffer
	u := assistIO{in: unreadCode{t}, out: &out, errOut: io.Discard, json: true}
	code := runJoinWith(context.Background(), []string{"--ticket-stdin", "--dry-run"}, u, func(string, bool) assist.Joiner { return assist.Joiner{} }, "linux", func(context.Context) bool { return false })
	if code != launchpad.ExitNeedsElevation || !strings.Contains(out.String(), "access code was not redeemed") {
		t.Fatalf("exit %d: %s", code, &out)
	}
}

func TestRevokeFailureStage(t *testing.T) {
	for _, id := range []string{"!", "x", "linux-test-session"} {
		var out bytes.Buffer
		code := runRevoke(context.Background(), []string{"--session", id, "--state-dir", t.TempDir()}, assistIO{out: &out, errOut: io.Discard, json: true})
		var report launchpad.Report
		if err := json.Unmarshal(out.Bytes(), &report); err != nil || code == 0 || report.Stage != launchpad.StageRevoke || report.ExitCode != code {
			t.Fatalf("exit %d: %s (%v)", code, &out, err)
		}
	}
}

func TestLinuxWizardNetworkSelection(t *testing.T) {
	for _, choice := range []string{"1", "2"} {
		p := launchpad.DefaultProfile()
		if err := configureWizardNetwork(bufio.NewReader(strings.NewReader(choice+"\n")), &p, &launchpad.Snapshot{Platform: launchpad.PlatformLinux}); err != nil {
			t.Fatal(err)
		}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		switch choice {
		case "1":
			if p.Transport.Mode != "tailnet" || !p.Transport.Install || p.Download.Strategy != "package-manager" {
				t.Fatalf("expected Tailnet install review: %+v", p.Transport)
			}
		case "2":
			if p.Transport.Mode != "lan" || p.Transport.Install || p.Exposure.Mode != "lan" || p.Exposure.FirewallPolicy != launchpad.FirewallStrict || !p.Safety.PreventSelfCut || p.SSH.PasswordAuthentication {
				t.Fatalf("LAN selection changed a safety policy: %+v", p)
			}
			s := launchpad.Snapshot{
				Platform: launchpad.PlatformLinux, SSHClient: launchpad.Capability{Installed: true}, SSHServer: launchpad.Capability{Installed: true},
				SSHPort: 22, SSHConfigValid: true, SSHAuthenticationChecked: true, SSHPubkeyAuthentication: true,
				SSHService: launchpad.ServiceState{Running: true}, AuthorizedKeysChecked: true, AuthorizedKeysCount: 1,
				Firewall: launchpad.FirewallState{Provider: "ufw", Enabled: true, Checked: true},
				Network:  launchpad.NetworkState{LANScopes: []string{"192.168.42.0/24"}},
			}
			plan := (launchpad.Planner{}).Build(p, s)
			if len(plan.Blockers) != 0 || len(plan.Actions) != 1 || plan.Actions[0].Operation != "configure_firewall" || !strings.Contains(strings.Join(plan.Actions[0].Command, " "), "192.168.42.0/24") {
				t.Fatalf("expected only a LAN-scoped action, got %+v", plan)
			}
		}
	}
}
