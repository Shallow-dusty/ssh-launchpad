package launchpad

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ApplySession executes only the reviewed phase. A dependency installation
// can expose a new SSH policy; the next phase needs its own reviewed digest.
func (e *Engine) ApplySession(ctx context.Context, profile Profile, options ApplyOptions) (Report, error) {
	report := newReport(StageApply, profile.Name, time.Now().UTC())
	report.SessionID = options.SessionID
	if !ValidSessionID(options.SessionID) || !options.Confirmed || options.ExpectedPlanDigest == "" {
		return finishReportError(report, ExitConfirmationRequired, errors.New("review and confirm the session plan before Apply"))
	}
	report, err := e.Apply(ctx, profile, options)
	report.SessionID = options.SessionID
	if err != nil || report.Plan == nil {
		return report, err
	}
	for _, result := range report.Results {
		if result.RebootRequired {
			return report, nil // Resume with the same session once restart is safe.
		}
	}
	for _, warning := range report.Plan.Warnings {
		if strings.HasPrefix(strings.ToLower(warning), "phased setup") {
			next, nextErr := e.PlanSession(ctx, profile, options.SessionID)
			if nextErr == nil && next.Plan != nil && next.Plan.NoChanges {
				return report, nil
			}
			report.Plan, report.Snapshot = next.Plan, next.Snapshot
			report.ReasonCode = ReasonPlanChanged
			return finishReportError(report, ExitConfirmationRequired, errors.New("reviewed phase completed; resume this session to review and confirm the next plan"))
		}
	}
	return report, nil
}
