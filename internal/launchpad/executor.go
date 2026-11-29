package launchpad

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type CommandRunner interface {
	Run(context.Context, []string, io.Writer) error
}

type OSCommandRunner struct{}

func (OSCommandRunner) Run(ctx context.Context, command []string, output io.Writer) error {
	if len(command) == 0 {
		return errors.New("no executable command is available for this action")
	}
	// #nosec G702 -- this is the executor boundary for confirmed engine plans and local recovery journals. The Hub does not dispatch commands.
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	configureChildProcess(cmd)
	cmd.Stdout = output
	cmd.Stderr = output
	return cmd.Run()
}

type Executor struct {
	Runner             CommandRunner
	MutationLock       func() (func(), error) // nil uses the system lock; injectable for fixture executors
	Sink               EventSink
	AdministratorCheck func(context.Context, Platform) bool
	Delay              func(context.Context, time.Duration) error
	RemoteLoginReady   func(context.Context) bool
	TransportCheck     func(context.Context, Platform) TransportState
	ManifestDir        string
}

func (e Executor) Apply(ctx context.Context, profile Profile, plan Plan, opts ApplyOptions) (final Report, finalErr error) {
	started := time.Now().UTC()
	report := newReport(StageApply, profile.Name, started)
	report.Plan = &plan
	if opts.WaitHuman < 0 || opts.WaitHuman > MaxHumanWait || (opts.SessionID != "" && !ValidSessionID(opts.SessionID)) {
		return finishReportError(report, ExitInvalidProfile, errors.New("invalid human-action wait or session ID"))
	}
	if !opts.Confirmed {
		report.ExitCode = ExitConfirmationRequired
		report.ReasonCode = ReasonConfirmationRequired
		report.Error = "Apply requires explicit confirmation."
		report.Finished = time.Now().UTC()
		return report, errors.New(report.Error)
	}
	if plan.RequiresPrivilegedReview && !e.isAdministrator(ctx, plan.Platform) {
		return applyNeedsElevation(profile.Name, plan, opts)
	}
	if len(plan.Blockers) > 0 {
		report.ExitCode = ExitVerificationFailed
		report.ReasonCode = ReasonVerificationFailed
		report.Error = "Apply is blocked: " + strings.Join(plan.Blockers, " ")
		report.Finished = time.Now().UTC()
		return report, errors.New(report.Error)
	}
	if plan.Session != nil && plan.Session.ID != opts.SessionID {
		return finishReportError(report, ExitInvalidProfile, errors.New("Apply session does not match the reviewed plan"))
	}
	if plan.NoChanges {
		report.Success = true
		report.ExitCode = ExitOK
		report.Finished = time.Now().UTC()
		return report, nil
	}
	for _, action := range plan.Actions {
		if !action.Mutating || len(action.Command) == 0 {
			report.ExitCode = ExitUnsupported
			report.ReasonCode = ReasonUnsupported
			report.Error = "The plan contains a manual or unsupported action and cannot be reported as successfully applied: " + action.ID
			report.Finished = time.Now().UTC()
			return report, errors.New(report.Error)
		}
	}
	if plan.SelfCutDetected && profile.Safety.PreventSelfCut && !opts.AllowSelfCut && !opts.ScheduleRisky {
		report.ExitCode = ExitSelfCutBlocked
		report.ReasonCode = ReasonSelfCutBlocked
		report.Error = "Self-cut risk detected: use a second control channel, --schedule-risky, or explicitly allow the risk."
		report.Finished = time.Now().UTC()
		return report, errors.New(report.Error)
	}
	if plan.SelfCutDetected {
		if err := preflightExternalVerify(opts.ExternalVerify); err != nil {
			report.ExitCode = ExitSelfCutBlocked
			report.ReasonCode = ReasonSelfCutBlocked
			report.Error = "Self-cut-sensitive work requires a reachable independent --external-verify-target: " + err.Error()
			report.Finished = time.Now().UTC()
			return report, errors.New(report.Error)
		}
		report.Warnings = append(report.Warnings, "The supplied verification endpoint was TCP-reachable before Apply: "+opts.ExternalVerify+". This does not prove channel independence; confirm recovery access and re-check from the controller after the action.")
	}
	if containsElevated(plan.Actions) && !e.isAdministrator(ctx, plan.Platform) {
		return applyNeedsElevation(profile.Name, plan, opts)
	}
	ctx, release, lockErr := e.mutationContext(ctx)
	if lockErr != nil {
		return mutationFailure(report, lockErr, opts.NonInteractive)
	}
	defer release()
	var session *sessionWrite
	if plan.Session != nil {
		var err error
		session, err = e.beginSession(opts.SessionID, plan, started)
		if err != nil {
			return finishReportError(report, ExitPartialFailure, fmt.Errorf("open managed session state: %w", err))
		}
		session.attach(&report)
		defer func() {
			if session.data.TailscaleJoined {
				final.SessionTransport = &session.data.Tailscale
			}
			if !final.Success && final.HumanAction == nil {
				if err := session.syncRollback(final, plan.Actions); err != nil {
					final.Warnings = append(final.Warnings, "Session manifest did not record recovery status: "+err.Error())
				}
			}
		}()
	}
	journalDir := opts.JournalDir
	if journalDir == "" {
		if session != nil {
			journalDir = filepath.Join(filepath.Dir(e.sessionDirectory()), "journals")
		} else {
			journalDir = stateDir(profile)
		}
	}
	if err := os.MkdirAll(journalDir, 0o700); err != nil {
		return finishReportError(report, ExitPartialFailure, fmt.Errorf("create journal directory: %w", err))
	}
	journal := Journal{SchemaVersion: SchemaVersion, ID: report.ID, Created: started, ProfileName: profile.Name, Status: "running", WriteAhead: true, Actions: plan.Actions}
	journalPath := filepath.Join(journalDir, report.ID+".journal.json")
	report.JournalPath = journalPath
	if err := writeJournalAtomic(journalPath, &journal); err != nil {
		return finishReportError(report, ExitPartialFailure, fmt.Errorf("persist journal before Apply: %w", err))
	}
	runner := e.Runner
	if runner == nil {
		runner = OSCommandRunner{}
	}
	var completed []Action
	for _, action := range plan.Actions {
		result := ActionResult{ActionID: action.ID, Status: "running", Started: time.Now().UTC()}
		e.emit(StageApply, action.ID, "started", action.Summary, &report)
		materializedCommand, err := materializeActionCommand(action, profile, plan.Platform)
		if err != nil {
			result.Status = "not-started"
			result.Error = err.Error()
			result.Finished = time.Now().UTC()
			report.Results = append(report.Results, result)
			return e.failAndRollback(ctx, profile, report, journal, journalPath, completed, opts, err)
		}
		command, cleanupArtifact, err := e.stageApplyArtifact(ctx, action, materializedCommand, profile, plan.Platform, journalDir, &report)
		if err != nil {
			result.Status = "not-started"
			result.Error = err.Error()
			result.Finished = time.Now().UTC()
			report.Results = append(report.Results, result)
			return e.failAndRollback(ctx, profile, report, journal, journalPath, completed, opts, err)
		}
		msi := isMSIAction(plan.Platform, command, action)
		if err := verifyInstaller(ctx, runner, plan.Platform, action, command, msi); err != nil {
			cleanupArtifact()
			result.Status = "not-started"
			result.Error = err.Error()
			result.Finished = time.Now().UTC()
			report.Results = append(report.Results, result)
			return e.failAndRollback(ctx, profile, report, journal, journalPath, completed, opts, err)
		}
		if action.SelfCutRisk && opts.ScheduleRisky {
			delay := e.Delay
			if delay == nil {
				delay = waitRiskDelay
			}
			e.emit(StageApply, action.ID, "waiting", "Waiting before the risky action while retaining the mutation lock; cancellation prevents this action.", &report)
			err = delay(ctx, time.Duration(profile.Safety.ScheduledDelaySecond)*time.Second)
			if err != nil {
				cleanupArtifact()
				result.Status = "not-started"
				result.Error = err.Error()
				result.Finished = time.Now().UTC()
				report.Results = append(report.Results, result)
				return e.failAndRollback(ctx, profile, report, journal, journalPath, completed, opts, err)
			}
		}
		// Persist the in-flight action before its first possible side effect.
		journal.Results = append(append([]ActionResult(nil), report.Results...), result)
		if err := writeJournalAtomic(journalPath, &journal); err != nil {
			cleanupArtifact()
			return e.failAndRollback(ctx, profile, report, journal, journalPath, completed, opts, err)
		}
		if err := session.before(action.ID); err != nil {
			cleanupArtifact()
			return e.failAndRollback(ctx, profile, report, journal, journalPath, completed, opts, err)
		}
		step, err := session.begin(action)
		if err != nil {
			cleanupArtifact()
			return e.failAndRollback(ctx, profile, report, journal, journalPath, completed, opts, fmt.Errorf("persist session preimage: %w", err))
		}
		completed = append(completed, action) // includes partially executed actions
		var buffer safeBuffer
		if msi {
			result.RebootRequired, err = e.runWindowsMSI(ctx, runner, command, &buffer)
		} else if plan.Platform == PlatformMacOS && (action.Operation == "authenticate_tailscale" || action.Operation == "enable_sshd") {
			actionCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
			err = runner.Run(actionCtx, command, &buffer)
			cancel()
		} else {
			err = runner.Run(ctx, command, &buffer)
		}
		cleanupArtifact()
		result.Output = buffer.String()
		if action.Operation == "authenticate_tailscale" {
			result.Output = redactCredentialText(result.Output, profile.Transport.AuthKey)
		}
		var human *HumanAction
		if err != nil && plan.Platform == PlatformMacOS {
			var resolved bool
			resolved, human = e.observeHumanAction(ctx, runner, action, opts, result.Output)
			if resolved {
				err = nil
			}
		}
		var transport TransportState
		if err == nil && action.Operation == "authenticate_tailscale" && (session != nil || profile.Transport.ExpectedTailnet != "") {
			transport = e.readTransport(ctx, plan.Platform)
			if !expectedTailnetMatches(profile.Transport.ExpectedTailnet, transport) ||
				(session != nil && (!transport.Online || transport.NodeID == "" || transport.IP == "")) {
				err = errors.New("no running Tailscale node on the expected Tailnet; SSH setup stopped")
			}
		}
		if err == nil {
			if manifestErr := session.finish(step, transport); manifestErr != nil {
				err = fmt.Errorf("update session manifest after action: %w", manifestErr)
			}
		}
		result.Finished = time.Now().UTC()
		if human != nil {
			// Keep the hardened preimage in place while the user handles the
			// OS prompt. Restoring a permissive config here could expose it
			// the moment the operator switches Remote Login on.
			result.Status = "needs-human-action"
			result.Error = human.Instruction
			report.Results = append(report.Results, result)
			journal.Status, journal.Results = "waiting-human-action", report.Results
			if err := writeJournalAtomic(journalPath, &journal); err != nil {
				return finishReportError(report, ExitPartialFailure, fmt.Errorf("record human-action pause: %w", err))
			}
			e.emit(StageApply, action.ID, "needs_human_action", human.Title, &report)
			return humanActionReport(report, human)
		}
		if err != nil {
			result.Status = "failed"
			executionError := err.Error()
			if action.Operation == "authenticate_tailscale" {
				executionError = redactCredentialText(executionError, profile.Transport.AuthKey)
			}
			if plan.Platform == PlatformLinux || plan.Platform == PlatformWSL {
				switch action.Operation {
				case "install_tailscale":
					executionError = "Tailscale package installation failed: " + executionError + ". " + linuxTailscalePrerequisite
				case "authenticate_tailscale":
					executionError = "Tailscale sign-in failed: " + executionError + ". Check that tailscaled is running and can reach Tailscale, and ask the controller to check the auth key and expected Tailnet."
				}
			}
			result.Error = executionError
			report.Results = append(report.Results, result)
			e.emit(StageApply, action.ID, "error", executionError, &report)
			return e.failAndRollback(ctx, profile, report, journal, journalPath, completed, opts, errors.New(executionError))
		}
		result.Status = "completed"
		report.Results = append(report.Results, result)
		if result.RebootRequired {
			const message = "Windows Installer reported that a restart is required; restart when safe and run Check again."
			report.Warnings = append(report.Warnings, message)
			e.emit(StageApply, action.ID, "reboot_required", message, &report)
		}
		e.emit(StageApply, action.ID, "completed", result.Status, &report)
		journal.Results = report.Results
		if err := writeJournalAtomic(journalPath, &journal); err != nil {
			return e.failAndRollback(ctx, profile, report, journal, journalPath, completed, opts, fmt.Errorf("persist journal after %s: %w", action.ID, err))
		}
	}
	journal.Status = "completed"
	journal.Results = report.Results
	if err := writeJournalAtomic(journalPath, &journal); err != nil {
		return e.failAndRollback(ctx, profile, report, journal, journalPath, completed, opts, fmt.Errorf("finalize journal: %w", err))
	}
	report.Success = true
	report.ExitCode = ExitOK
	report.Finished = time.Now().UTC()
	return report, nil
}

// materializeActionCommand replaces the tailscale auth marker with the real
// command carrying the profile's auth key. This happens only inside Apply, so
// the secret stays out of the reviewable plan, the journal, and staged
// artifacts. The key briefly appears in the child process argv; that
// trade-off is recorded in docs/threat-model.md.
func materializeActionCommand(action Action, profile Profile, platform Platform) ([]string, error) {
	if len(action.Command) != 1 || action.Command[0] != tailscaleAuthCommandMarker {
		return action.Command, nil
	}
	key := strings.TrimSpace(profile.Transport.AuthKey)
	if key == "" {
		return nil, errors.New("tailscale authentication was planned without an auth key")
	}
	switch platform {
	case PlatformWindows:
		// A freshly installed tailscale.exe may not be on PATH yet, so poll
		// briefly before giving up; the install action immediately precedes
		// this one in the same Apply run.
		quotedKey := strings.ReplaceAll(key, "'", "''")
		script := fmt.Sprintf(`$ErrorActionPreference='Stop'; $key='%s'; $exe=$null; $pf=[Environment]::GetFolderPath([Environment+SpecialFolder]::ProgramFiles); for($i=0;$i -lt 30 -and !$exe;$i++){ foreach($rel in @('Tailscale\tailscale.exe','Tailscale IPN\tailscale.exe')){$candidate=Join-Path $pf $rel; if(Test-Path -LiteralPath $candidate -PathType Leaf){$exe=$candidate;break}}; if(!$exe){Start-Sleep -Seconds 1} }; if(!$exe){throw 'tailscale.exe was not found after installation'}; & $exe up ("--auth-key="+$key); if($LASTEXITCODE -ne 0){throw 'Tailscale authentication failed'}`, quotedKey)
		return psCommand(script), nil
	case PlatformLinux, PlatformWSL, PlatformMacOS:
		return []string{tailscaleExecutable(platform), "up", "--auth-key=" + key}, nil
	default:
		return nil, fmt.Errorf("tailscale authentication is unsupported on platform %q", platform)
	}
}

func (e Executor) Rollback(ctx context.Context, journalPath string) (Report, error) {
	return e.RollbackVerified(ctx, journalPath, "")
}

// RollbackVerified binds an elevated recovery request to the exact reviewed
// bytes. This is separate from the journal's advisory self-computed digest.
func (e Executor) RollbackVerified(ctx context.Context, journalPath, expectedDigest string) (Report, error) {
	started := time.Now().UTC()
	report := newReport(StageRollback, "", started)
	report.JournalPath = journalPath
	ctx, release, lockErr := e.mutationContext(ctx)
	if lockErr != nil {
		// Diagnose a missing path without asking for elevation. A protected
		// journal may not be visible until elevated; its actual contents and
		// identity are still validated only while holding the mutation lock.
		if errors.Is(lockErr, errMutationNeedsRoot) {
			if _, err := os.Lstat(journalPath); errors.Is(err, os.ErrNotExist) {
				return finishReportError(report, ExitInvalidProfile, fmt.Errorf("read rollback journal: %w", err))
			}
		}
		return mutationFailure(report, lockErr, false)
	}
	defer release()
	journal, warnings, err := readJournal(journalPath, expectedDigest)
	if err != nil {
		return finishReportError(report, ExitInvalidProfile, fmt.Errorf("read rollback journal: %w", err))
	}
	report.Warnings = append(report.Warnings, warnings...)
	report.ProfileName = journal.ProfileName
	if journal.Status == "rolled-back" {
		report.Success = true
		report.ExitCode = ExitOK
		report.Finished = time.Now().UTC()
		return report, nil
	}
	runner := e.Runner
	if runner == nil {
		runner = OSCommandRunner{}
	}
	if !journal.WriteAhead && journal.Status == "running" && len(journal.Actions) > 0 {
		return finishReportError(report, ExitPartialFailure, errors.New("legacy interrupted journal has unknown action state; inspect recorded commands and backups before manual recovery"))
	}
	unresolved := false
	for _, action := range journal.Actions {
		if resultHasStatus(journal.Results, action.ID, "scheduled") {
			return finishReportError(report, ExitPartialFailure, errors.New("legacy background action may still be running; verify it has stopped and recover manually before any new Apply"))
		}
		if !action.Reversible && resultAttempted(journal.Results, action.ID) {
			report.Warnings = append(report.Warnings, "Irreversible action is not undone: "+action.ID)
			if !resultHasStatus(journal.Results, action.ID, "completed") {
				unresolved = true
			}
		}
	}
	for i := len(journal.Actions) - 1; i >= 0; i-- {
		action := journal.Actions[i]
		if !action.Reversible || len(action.RollbackCommand) == 0 || !resultAttempted(journal.Results, action.ID) || resultHasStatus(journal.Results, action.ID, "rolled-back") {
			continue
		}
		var buffer safeBuffer
		result := ActionResult{ActionID: action.ID, Status: "rollback-running", Started: time.Now().UTC()}
		err := runner.Run(ctx, action.RollbackCommand, &buffer)
		result.Output = buffer.String()
		result.Finished = time.Now().UTC()
		if err != nil {
			result.Status = "rollback-failed"
			result.Error = err.Error()
			report.Results = append(report.Results, result)
			journal.Status = "rollback-failed"
			journal.Results = append(journal.Results, result)
			_ = writeJournalAtomic(journalPath, &journal)
			return finishReportError(report, ExitPartialFailure, err)
		}
		result.Status = "rolled-back"
		report.Results = append(report.Results, result)
		journal.Results = append(journal.Results, result)
		if err := writeJournalAtomic(journalPath, &journal); err != nil {
			return finishReportError(report, ExitPartialFailure, fmt.Errorf("persist rollback result: %w", err))
		}
	}
	if unresolved {
		journal.Status = "rollback-incomplete"
		if err := writeJournalAtomic(journalPath, &journal); err != nil {
			return finishReportError(report, ExitPartialFailure, err)
		}
		return finishReportError(report, ExitPartialFailure, errors.New("reversible changes restored, but an interrupted irreversible action needs manual verification"))
	}
	journal.Status = "rolled-back"
	if err := writeJournalAtomic(journalPath, &journal); err != nil {
		return finishReportError(report, ExitPartialFailure, fmt.Errorf("Rollback completed but the journal could not be updated: %w", err))
	}
	report.Success = true
	report.ExitCode = ExitOK
	report.Finished = time.Now().UTC()
	return report, nil
}

func (e Executor) failAndRollback(ctx context.Context, profile Profile, report Report, journal Journal, journalPath string, completed []Action, opts ApplyOptions, cause error) (Report, error) {
	report.Success = false
	report.ExitCode = ExitPartialFailure
	report.ReasonCode = ReasonExecutionFailed
	var artifactErr *artifactVerificationError
	if errors.As(cause, &artifactErr) {
		report.ExitCode = ExitDownloadFailure
		report.ReasonCode = ReasonDownloadFailed
	}
	report.Error = cause.Error()
	if opts.AutoRollback || profile.Safety.AutoRollback {
		// Cancellation stops forward work, not its bounded recovery.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		runner := e.Runner
		if runner == nil {
			runner = OSCommandRunner{}
		}
		for i := len(completed) - 1; i >= 0; i-- {
			action := completed[i]
			if !action.Reversible || len(action.RollbackCommand) == 0 {
				continue
			}
			var output safeBuffer
			result := ActionResult{ActionID: action.ID, Status: "rollback-running", Started: time.Now().UTC()}
			err := runner.Run(ctx, action.RollbackCommand, &output)
			result.Output = output.String()
			result.Finished = time.Now().UTC()
			if err != nil {
				result.Status = "rollback-failed"
				result.Error = err.Error()
			} else {
				result.Status = "rolled-back"
			}
			report.Results = append(report.Results, result)
		}
	}
	report.Finished = time.Now().UTC()
	journal.Status = "failed"
	journal.Results = report.Results
	if journalErr := writeJournalAtomic(journalPath, &journal); journalErr != nil {
		report.Warnings = append(report.Warnings, "The failure journal could not be updated: "+journalErr.Error())
	}
	return report, cause
}

func waitRiskDelay(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (e Executor) emit(stage Stage, actionID, kind, message string, report *Report) {
	event := Event{Timestamp: time.Now().UTC(), Stage: stage, ActionID: actionID, Kind: kind, Message: message}
	report.Events = append(report.Events, event)
	if e.Sink != nil {
		e.Sink(event)
	}
}

func preflightExternalVerify(target string) error {
	if target == "" {
		return errors.New("target is missing")
	}
	if _, _, err := net.SplitHostPort(target); err != nil {
		return fmt.Errorf("target must be host:port: %w", err)
	}
	connection, err := net.DialTimeout("tcp", target, 5*time.Second)
	if err != nil {
		return fmt.Errorf("%s is not reachable before scheduling: %w", target, err)
	}
	return connection.Close()
}

func sanitizeTaskID(value string) string {
	var builder strings.Builder
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			builder.WriteRune(r)
		}
	}
	if builder.Len() == 0 {
		return "action"
	}
	return builder.String()
}

func (e Executor) isAdministrator(ctx context.Context, platform Platform) bool {
	if e.AdministratorCheck != nil {
		return e.AdministratorCheck(ctx, platform)
	}
	return detectAdministrator(ctx, platform)
}

func applyNeedsElevation(profile string, plan Plan, opts ApplyOptions) (Report, error) {
	report, err := failedApplyReport(profile, &plan, ExitNeedsElevation, ReasonElevationRequired,
		"Administrator privileges are needed to prepare a fresh plan. Review and confirm that plan before Apply.")
	if !opts.NonInteractive {
		return report, err
	}
	return ApplyPermissionReport(report, opts.SessionID)
}

func containsElevated(actions []Action) bool {
	for _, action := range actions {
		if action.Mutating && action.RequiresElevation && len(action.Command) > 0 {
			return true
		}
	}
	return false
}

func resultAttempted(results []ActionResult, id string) bool {
	for _, result := range results {
		if result.ActionID == id && (result.Status == "running" || result.Status == "failed" || result.Status == "completed" || result.Status == "scheduled" || result.Status == "needs-human-action") {
			return true
		}
	}
	return false
}

func resultHasStatus(results []ActionResult, id, status string) bool {
	for _, result := range results {
		if result.ActionID == id && result.Status == status {
			return true
		}
	}
	return false
}

type artifactVerificationError struct {
	cause error
}

func (e *artifactVerificationError) Error() string {
	return "offline artifact verification failed: " + e.cause.Error()
}

func (e *artifactVerificationError) Unwrap() error {
	return e.cause
}

func stageVerifiedActionArtifact(action Action, command []string, journalDir, reportID string) ([]string, func(), error) {
	source := strings.TrimSpace(action.Params["artifactPath"])
	if source == "" {
		return command, func() {}, nil
	}
	expected := strings.TrimSpace(action.Params["artifactSHA256"])
	decoded, err := hex.DecodeString(expected)
	if err != nil || len(decoded) != sha256.Size {
		return nil, func() {}, &artifactVerificationError{cause: errors.New("a valid SHA-256 is required")}
	}
	if len(command) == 0 || filepath.Clean(command[0]) != filepath.Clean(source) {
		return nil, func() {}, &artifactVerificationError{cause: errors.New("the planned executable does not match artifactPath")}
	}
	info, err := os.Lstat(source)
	if err != nil {
		return nil, func() {}, &artifactVerificationError{cause: err}
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return nil, func() {}, &artifactVerificationError{cause: errors.New("the offline artifact must be a regular non-symlink file")}
	}
	input, err := os.Open(source)
	if err != nil {
		return nil, func() {}, &artifactVerificationError{cause: err}
	}
	defer input.Close()
	openedInfo, err := input.Stat()
	if err != nil || !openedInfo.Mode().IsRegular() {
		if err == nil {
			err = errors.New("the opened offline artifact is not a regular file")
		}
		return nil, func() {}, &artifactVerificationError{cause: err}
	}
	stage, err := os.MkdirTemp(journalDir, ".verified-"+sanitizeTaskID(reportID)+"-")
	if err != nil {
		return nil, func() {}, &artifactVerificationError{cause: err}
	}
	cleanup := func() {
		_ = os.Remove(filepath.Join(stage, "payload"+filepath.Ext(source)))
		_ = os.Remove(stage)
	}
	destination := filepath.Join(stage, "payload"+filepath.Ext(source))
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		cleanup()
		return nil, func() {}, &artifactVerificationError{cause: err}
	}
	hash := sha256.New()
	const maxArtifactBytes = int64(2 * 1024 * 1024 * 1024)
	written, copyErr := io.Copy(io.MultiWriter(output, hash), io.LimitReader(input, maxArtifactBytes+1))
	if copyErr == nil && written > maxArtifactBytes {
		copyErr = errors.New("the offline artifact exceeds the 2 GiB size limit")
	}
	if copyErr == nil {
		copyErr = output.Sync()
	}
	if closeErr := output.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		cleanup()
		return nil, func() {}, &artifactVerificationError{cause: copyErr}
	}
	actual := hex.EncodeToString(hash.Sum(nil))
	if !strings.EqualFold(actual, expected) {
		cleanup()
		return nil, func() {}, &artifactVerificationError{cause: fmt.Errorf("SHA-256 mismatch: expected %s, got %s", expected, actual)}
	}
	stagedCommand := append([]string(nil), command...)
	stagedCommand[0] = destination
	return stagedCommand, cleanup, nil
}

func finishReportError(report Report, code int, err error) (Report, error) {
	report.Success = false
	report.ExitCode = code
	if report.ReasonCode == "" {
		report.ReasonCode = failureReason(report.Stage, code)
	}
	report.Error = err.Error()
	report.Finished = time.Now().UTC()
	return report, err
}

func newReport(stage Stage, profile string, started time.Time) Report {
	return Report{SchemaVersion: SchemaVersion, Version: Version, ID: fmt.Sprintf("%s-%d", stage, started.UnixNano()), Stage: stage, Started: started, ProfileName: profile}
}

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	const max = 64 * 1024
	value := b.b.String()
	if len(value) > max {
		return value[:max] + "\n[output truncated]"
	}
	return value
}
