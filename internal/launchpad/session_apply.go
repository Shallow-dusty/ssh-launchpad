package launchpad

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ApplySession continues only the phased dependencies of the same reviewed
// profile. The first plan digest remains bound even when the caller crosses
// the single elevated helper boundary.
func (e *Engine) ApplySession(ctx context.Context, profile Profile, options ApplyOptions) (Report, error) {
	report := newReport(StageApply, profile.Name, time.Now().UTC())
	report.SessionID = options.SessionID
	if !ValidSessionID(options.SessionID) || !options.Confirmed || options.ExpectedPlanDigest == "" {
		return finishReportError(report, ExitConfirmationRequired, errors.New("review and confirm the session plan before Apply"))
	}
	ctx, release, err := mutationContext(ctx)
	if err != nil {
		report.ReasonCode = ReasonMutationBusy
		return finishReportError(report, ExitConfirmationRequired, err)
	}
	defer release()
	var results []ActionResult
	var events []Event
	var warnings []string
	journal, manifest := "", ""
	var joined *TransportState
	for phase := 0; phase < 6; phase++ {
		if phase > 0 {
			preflight, err := e.PlanSession(ctx, profile, options.SessionID)
			if err != nil || preflight.Plan == nil {
				report = preflight
				return report, err
			}
			if preflight.Plan.NoChanges {
				break
			}
			options.ExpectedPlanDigest = preflight.Plan.Digest
		}
		report, err = e.Apply(ctx, profile, options)
		report.SessionID = options.SessionID
		results = append(results, report.Results...)
		events = append(events, report.Events...)
		warnings = append(warnings, report.Warnings...)
		if report.JournalPath != "" {
			journal = report.JournalPath
		}
		if report.ManifestPath != "" {
			manifest = report.ManifestPath
		}
		report.Results, report.Events, report.Warnings = results, events, warnings
		report.JournalPath, report.ManifestPath = journal, manifest
		if report.SessionTransport != nil {
			joined = report.SessionTransport
		}
		report.SessionTransport = joined
		if err != nil {
			return report, err
		}
		for _, result := range report.Results {
			if result.RebootRequired {
				return report, nil // Resume with the same session once restart is safe.
			}
		}
		phased := false
		if report.Plan != nil {
			for _, warning := range report.Plan.Warnings {
				phased = phased || strings.HasPrefix(strings.ToLower(warning), "phased setup")
			}
		}
		if !phased {
			return report, nil
		}
		if phase == 5 {
			return finishReportError(report, ExitPartialFailure, errors.New("dependency phases did not converge; review the session journal and Check again"))
		}
	}
	return report, nil
}
