package launchpad

import (
	"context"
	"fmt"
	"testing"
)

func TestExternalKeyProviderStillReportsMacAuthentication(t *testing.T) {
	s := Snapshot{Platform: PlatformMacOS, IsAdministrator: true}
	err := fmt.Errorf("%w in fixture", errExternalKeysCommand)
	recordSSHPolicyFailure(context.Background(), &s, err, func(context.Context, Snapshot) effectiveSSHConfig {
		return effectiveSSHConfig{Checked: true, PubkeyAuthentication: true, AuthorizedKeysFile: "/unsupported", Ports: []int{22}}
	})
	if !s.SSHConfigValid || !s.SSHAuthenticationChecked || !s.SSHPubkeyAuthentication || s.SSHAuthorizedKeysFileChecked || s.SSHAuthorizedKeysFile != "" {
		t.Fatalf("read-only authentication evidence lost or unsupported key source trusted: %+v", s)
	}
	p := DefaultProfile()
	p.SSH.Port = 22
	plan := (Planner{}).Build(p, s)
	if len(plan.Actions) != 0 || len(plan.Blockers) != 1 || plan.Blockers[0] != err.Error() || plan.RequiresPrivilegedReview {
		t.Fatalf("external key provider must still block: %+v", plan)
	}
}

func TestUnreadablePolicyNeedsReviewNotSpeculativeRepair(t *testing.T) {
	for _, platform := range []Platform{PlatformMacOS, PlatformWindows, PlatformLinux} {
		t.Run(string(platform), func(t *testing.T) {
			p := DefaultProfile()
			s := healthySnapshot(platform)
			s.IsAdministrator = false
			s.AuthorizedKeysChecked = false
			if platform == PlatformMacOS {
				p.Exposure.FirewallPolicy = FirewallNone
				s.SSHAuthenticationChecked = false
				s.SSHConfigValid = false
			} else {
				s.Firewall.Checked = false
				s.firewallReadLimited = true
			}
			plan := (Planner{}).Build(p, s)
			if !plan.RequiresPrivilegedReview || plan.NoChanges || len(plan.Blockers) == 0 {
				t.Fatalf("missing permission gate: %+v", plan)
			}
			if platform == PlatformMacOS {
				for _, a := range plan.Actions {
					if a.ID == "configure-sshd" {
						t.Fatal("unreadable macOS configuration treated as drift")
					}
				}
			}
			e := NewEngine(nil)
			e.Probe = &sequenceProbe{snapshots: []Snapshot{s}}
			e.Executor.AdministratorCheck = func(context.Context, Platform) bool { return false }
			e.Executor.MutationLock = func() (func(), error) { t.Fatal("acquired lock during review"); return nil, nil }
			for _, unattended := range []bool{false, true} {
				r, err := e.Apply(context.Background(), p, ApplyOptions{Confirmed: true, NonInteractive: unattended, ExpectedPlanDigest: plan.Digest})
				want := ExitNeedsElevation
				if unattended {
					want = ExitNeedsHumanAction
				}
				if err == nil || r.ExitCode != want || r.Plan == nil {
					t.Fatalf("expected permission handoff, got %+v", r)
				}
			}
			s.SSHPolicyError = "external key policy"
			plan = (Planner{}).Build(p, s)
			if plan.RequiresPrivilegedReview {
				t.Fatal("privilege would not resolve a hard policy blocker")
			}
		})
	}
}
