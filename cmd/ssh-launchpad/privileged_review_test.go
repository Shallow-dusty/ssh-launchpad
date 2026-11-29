package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Shallow-dusty/ssh-launchpad/internal/elevation"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

func TestElevatedReviewRequiresNewDigestBeforeMutation(t *testing.T) {
	old, fresh := strings.Repeat("1", 64), strings.Repeat("2", 64)
	for _, tc := range []struct {
		name, answer              string
		blocked, automated, apply bool
	}{
		{"fresh confirmation", fresh, false, false, true}, {"details before confirmation", "?\n" + fresh, false, false, true}, {"old review", old, false, false, false}, {"blank", "", false, false, false}, {"blocked", fresh, true, false, false}, {"noninteractive", fresh, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var displayed bytes.Buffer
			calls := 0
			exchange := func(_ context.Context, makeReq func(string) elevation.Request) (launchpad.Report, error) {
				calls++
				req := makeReq("response.json")
				if calls == 1 {
					if req.Operation != launchpad.StagePlan || req.Options.Confirmed || req.Options.ExpectedPlanDigest != "" {
						t.Fatal("first helper was not a read-only plan")
					}
					plan := &launchpad.Plan{Digest: fresh, ReviewedWithElevation: true}
					if tc.blocked {
						plan.Blockers = []string{"unsupported policy"}
					}
					return launchpad.Report{Stage: launchpad.StagePlan, Success: true, Plan: plan}, nil
				}
				if !tc.apply || req.Operation != launchpad.StageApply || !req.Options.Confirmed || req.Options.ExpectedPlanDigest != fresh {
					t.Fatal("unreviewed elevated mutation")
				}
				return launchpad.Report{Stage: launchpad.StageApply, Success: true}, nil
			}
			r, err := reviewThenApply(context.Background(), launchpad.DefaultProfile(), launchpad.ApplyOptions{Confirmed: true, ExpectedPlanDigest: old, NonInteractive: tc.automated}, strings.NewReader(tc.answer+"\n"), &displayed, exchange)
			if (err == nil) != tc.apply || r.Success != tc.apply || (calls == 2) != tc.apply {
				t.Fatalf("unexpected review outcome: calls=%d report=%+v err=%v", calls, r, err)
			}
			if strings.Contains(displayed.String(), `"profileName":`) != strings.HasPrefix(tc.answer, "?") {
				t.Fatal("full JSON should be opt-in")
			}
			if !tc.automated && !strings.Contains(displayed.String(), fresh) {
				t.Fatal("review did not show new digest")
			}
		})
	}
}
