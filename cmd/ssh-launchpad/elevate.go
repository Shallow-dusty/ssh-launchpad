package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	elevationprotocol "github.com/Shallow-dusty/ssh-launchpad/internal/elevation"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

func executeElevatedReport(ctx context.Context, profile launchpad.Profile, options launchpad.ApplyOptions, in io.Reader, out io.Writer, windows bool) (launchpad.Report, error) {
	if windows && options.JournalDir == "" {
		programData := os.Getenv("ProgramData")
		if programData == "" {
			programData = `C:\ProgramData`
		}
		options.JournalDir = filepath.Join(programData, "SSH Launchpad")
	}
	return reviewThenApply(ctx, profile, options, in, out, func(ctx context.Context, request func(string) elevationprotocol.Request) (launchpad.Report, error) {
		return executeProtocolRequest(ctx, profile.Name, windows, options.NonInteractive, request)
	})
}

type elevationExchange func(context.Context, func(string) elevationprotocol.Request) (launchpad.Report, error)

func reviewThenApply(ctx context.Context, profile launchpad.Profile, options launchpad.ApplyOptions, in io.Reader, out io.Writer, exchange elevationExchange) (launchpad.Report, error) {
	review, err := exchange(ctx, func(response string) elevationprotocol.Request {
		return elevationprotocol.NewPlanRequest(profile, options.SessionID, response, "", string(currentLanguage))
	})
	if err != nil {
		return review, err
	}
	reject := func(code int, reason launchpad.FailureReason, message string) (launchpad.Report, error) {
		review.Success, review.ExitCode, review.ReasonCode, review.Error = false, code, reason, message
		return review, errors.New(message)
	}
	if !review.Success || review.Stage != launchpad.StagePlan || review.Plan == nil || !review.Plan.ReviewedWithElevation {
		return reject(launchpad.ExitNeedsElevation, launchpad.ReasonElevationRequired, "The helper did not return a privileged plan.")
	}
	if in == nil || options.NonInteractive {
		return reject(launchpad.ExitConfirmationRequired, launchpad.ReasonConfirmationRequired, tr("reviewPrivilegedPlan"))
	}
	if confirmation, err := confirmDisplayedPlan(review, in, out); err != nil {
		return confirmation, err
	}
	options.Confirmed, options.ExpectedPlanDigest = true, review.Plan.Digest
	return exchange(ctx, func(response string) elevationprotocol.Request {
		request := elevationprotocol.NewRequest(profile, options, response, "", string(currentLanguage))
		if options.SessionID != "" {
			request.Operation = launchpad.StageJoin
		}
		return request
	})
}

func confirmDisplayedPlan(review launchpad.Report, in io.Reader, out io.Writer) (launchpad.Report, error) {
	plan := review.Plan
	writePlainPlan(out, plan)
	fmt.Fprintf(out, "digest: %s\n", plan.Digest)
	fail := func(code int, reason launchpad.FailureReason, message string) (launchpad.Report, error) {
		review.Success, review.ExitCode, review.ReasonCode, review.Error = false, code, reason, message
		return review, errors.New(message)
	}
	if len(plan.Blockers) != 0 {
		return fail(launchpad.ExitVerificationFailed, launchpad.ReasonVerificationFailed, strings.Join(plan.Blockers, " "))
	}
	reader := bufio.NewReader(in)
	for {
		fmt.Fprintln(out, tr("reviewDigest"))
		answer, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		answer = strings.TrimSpace(answer)
		if answer == "?" {
			enc := json.NewEncoder(out)
			enc.SetIndent("", "  ")
			if err := enc.Encode(plan); err != nil {
				break
			}
			continue
		}
		if plan.Digest != "" && strings.EqualFold(answer, plan.Digest) {
			return review, nil
		}
		break
	}
	return fail(launchpad.ExitConfirmationRequired, launchpad.ReasonConfirmationRequired, tr("noChanges"))
}

func executeProtocolRequest(ctx context.Context, profileName string, windows, nonInteractive bool, newRequest func(string) elevationprotocol.Request) (launchpad.Report, error) {
	permissionFailure := func(err error, code int) (launchpad.Report, error) {
		now := time.Now().UTC()
		return launchpad.Report{SchemaVersion: launchpad.SchemaVersion, Version: launchpad.Version, Stage: launchpad.StageApply,
			Started: now, Finished: now, ExitCode: code, ProfileName: profileName,
			Error: err.Error(), ReasonCode: launchpad.ReasonElevationRequired}, err
	}
	directory, err := os.MkdirTemp("", "ssh-launchpad-elevate-*")
	if err != nil {
		return permissionFailure(err, launchpad.ExitNeedsElevation)
	}
	defer os.RemoveAll(directory)
	responsePath := filepath.Join(directory, "response.json")
	if err := elevationprotocol.PrecreateFile(responsePath); err != nil {
		return permissionFailure(err, launchpad.ExitNeedsElevation)
	}
	request := newRequest(responsePath)
	if windows && request.Operation != launchpad.StageRevoke {
		if nonInteractive {
			return permissionFailure(errors.New("interactive UAC is disabled for this request"), launchpad.ExitNeedsElevation)
		}
		request.WindowsTarget, err = launchpad.CurrentWindowsTarget()
		if err != nil {
			return permissionFailure(err, launchpad.ExitNeedsElevation)
		}
	}
	requestPath := filepath.Join(directory, "request.json")
	digest, err := elevationprotocol.WriteRequest(requestPath, request)
	if err != nil {
		return permissionFailure(err, launchpad.ExitNeedsElevation)
	}
	executable, err := os.Executable()
	if err != nil {
		return permissionFailure(err, launchpad.ExitNeedsElevation)
	}
	if windows && nonInteractive {
		return permissionFailure(errors.New("interactive UAC is disabled for this request"), launchpad.ExitNeedsElevation)
	}
	err = invokeElevated(ctx, executable, requestPath, digest, nonInteractive)
	response, readErr := elevationprotocol.ReadResponse(responsePath)
	if readErr != nil {
		if errors.Is(err, errPermissionCancelled) {
			return permissionFailure(errors.New(tr("permissionCancelled")), launchpad.ExitNeedsElevation)
		}
		if err != nil {
			return permissionFailure(fmt.Errorf("elevated helper failed: %w", err), launchpad.ExitNeedsElevation)
		}
		return permissionFailure(readErr, launchpad.ExitVerificationFailed)
	}
	report := response.Report
	if response.Error != "" && report.Error == "" {
		report.Error = response.Error
	}
	if !report.Success && report.Error != "" {
		return report, &reportError{report: report, cause: err}
	}
	return report, err
}

var errPermissionCancelled = errors.New("elevation request cancelled")
