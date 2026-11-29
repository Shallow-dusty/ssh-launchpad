package launchpad

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"time"
)

// CurrentProcessElevated reports whether this process already holds
// administrative rights, without running a full system probe.
func CurrentProcessElevated(ctx context.Context) bool {
	return detectAdministrator(ctx, Platform(runtime.GOOS))
}

type Engine struct {
	Probe    Probe
	Planner  Planner
	Executor Executor
}

func NewEngine(sink EventSink) *Engine {
	return &Engine{Probe: SystemProbe{}, Planner: Planner{}, Executor: Executor{Sink: sink}}
}

func (e *Engine) Check(ctx context.Context, profile Profile) (Report, error) {
	started := time.Now().UTC()
	report := newReport(StageCheck, profile.Name, started)
	snapshot, err := e.Probe.Check(ctx, profile)
	report.Snapshot = &snapshot
	report.Finished = time.Now().UTC()
	if err != nil {
		report.ExitCode = ExitVerificationFailed
		report.Error = err.Error()
		report.ReasonCode = ReasonProbeFailed
		return report, err
	}
	report.Success = true
	report.ExitCode = ExitOK
	return report, nil
}

func (e *Engine) PlanSession(ctx context.Context, profile Profile, sessionID string) (Report, error) {
	if !ValidSessionID(sessionID) {
		return finishReportError(newReport(StagePlan, profile.Name, time.Now().UTC()), ExitInvalidProfile, errors.New("invalid session ID"))
	}
	profile.sessionID = sessionID
	return e.Plan(ctx, profile)
}

func (e *Engine) Plan(ctx context.Context, profile Profile) (Report, error) {
	started := time.Now().UTC()
	report := newReport(StagePlan, profile.Name, started)
	snapshot, err := e.Probe.Check(ctx, profile)
	report.Snapshot = &snapshot
	if err != nil {
		report.ExitCode = ExitVerificationFailed
		report.Error = err.Error()
		report.ReasonCode = ReasonProbeFailed
		report.Finished = time.Now().UTC()
		return report, err
	}
	plan := e.Planner.Build(profile, snapshot)
	report.Plan = &plan
	report.Success = true
	report.ExitCode = ExitOK
	report.Finished = time.Now().UTC()
	return report, nil
}

func (e *Engine) Apply(ctx context.Context, profile Profile, opts ApplyOptions) (Report, error) {
	ctx, release, lockErr := mutationContext(ctx)
	if lockErr != nil {
		return failedApplyReport(profile.Name, nil, ExitConfirmationRequired, ReasonMutationBusy, lockErr.Error())
	}
	defer release()
	var planReport Report
	var err error
	if opts.SessionID != "" {
		planReport, err = e.PlanSession(ctx, profile, opts.SessionID)
	} else {
		planReport, err = e.Plan(ctx, profile)
	}
	if err != nil {
		return planReport, err
	}
	if opts.Confirmed {
		if strings.TrimSpace(opts.ExpectedPlanDigest) == "" {
			return failedApplyReport(profile.Name, planReport.Plan, ExitConfirmationRequired, ReasonConfirmationRequired, "Apply requires the digest of the explicitly reviewed plan.")
		}
		if !strings.EqualFold(strings.TrimSpace(opts.ExpectedPlanDigest), planReport.Plan.Digest) {
			return failedApplyReport(profile.Name, planReport.Plan, ExitConfirmationRequired, ReasonPlanChanged, "The machine state or profile changed after Plan. Review and confirm the new plan before Apply.")
		}
	}
	return e.Executor.Apply(ctx, profile, *planReport.Plan, opts)
}

func failedApplyReport(profile string, plan *Plan, code int, reason FailureReason, message string) (Report, error) {
	report := newReport(StageApply, profile, time.Now().UTC())
	report.Plan = plan
	report.ExitCode = code
	report.ReasonCode = reason
	report.Error = message
	report.Finished = time.Now().UTC()
	return report, errors.New(message)
}

func (e *Engine) Verify(ctx context.Context, profile Profile) (Report, error) {
	started := time.Now().UTC()
	report := newReport(StageVerify, profile.Name, started)
	snapshot, err := e.Probe.Check(ctx, profile)
	report.Snapshot = &snapshot
	if err != nil {
		report.ExitCode = ExitVerificationFailed
		report.Error = err.Error()
		report.ReasonCode = ReasonProbeFailed
		report.Finished = time.Now().UTC()
		return report, err
	}
	plan := e.Planner.Build(profile, snapshot)
	report.Plan = &plan
	report.Warnings = append(report.Warnings, plan.Warnings...)
	if !plan.NoChanges || len(plan.Blockers) > 0 {
		message := "Verification found remaining drift."
		if len(plan.Blockers) > 0 {
			message = "Verification is blocked: " + strings.Join(plan.Blockers, " ")
		}
		return finishReportError(report, ExitVerificationFailed, errors.New(message))
	}
	if profile.configuresSSH() && snapshot.Platform == PlatformWindows &&
		(!snapshot.SSHService.ListenerChecked || !snapshot.SSHService.ListenerOwned || snapshot.SSHService.ProcessID <= 0) {
		return finishReportError(report, ExitVerificationFailed, errors.New("cannot attribute the SSH port's listening sockets to the registered sshd service PID"))
	}
	report.Connection, err = verifiedConnection(profile, snapshot)
	if err != nil {
		return finishReportError(report, ExitVerificationFailed, err)
	}
	if profile.configuresSSH() {
		switch profile.firewallPolicy() {
		case FirewallNone:
			report.FirewallConfidence = FirewallUnmanaged
		case FirewallScopedAssist:
			report.FirewallConfidence = FirewallScopedForeignPreserved
		case FirewallStrict:
			report.FirewallConfidence = FirewallStrictScoped
		}
	}
	report.Finished = time.Now().UTC()
	report.Success = true
	report.ExitCode = ExitOK
	return report, nil
}
