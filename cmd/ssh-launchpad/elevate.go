package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	elevationprotocol "github.com/Shallow-dusty/ssh-launchpad/internal/elevation"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

func executeElevatedRequest(profile launchpad.Profile, options launchpad.ApplyOptions, lang language, windows bool) (bool, int, error) {
	report, err := executeElevatedReport(context.Background(), profile, options, lang, windows)
	return report.Success, report.ExitCode, err
}

func executeElevatedReport(ctx context.Context, profile launchpad.Profile, options launchpad.ApplyOptions, lang language, windows bool) (launchpad.Report, error) {
	if windows && options.JournalDir == "" {
		programData := os.Getenv("ProgramData")
		if programData == "" {
			programData = `C:\ProgramData`
		}
		options.JournalDir = filepath.Join(programData, "SSH Launchpad")
	}
	return executeProtocolRequest(ctx, profile.Name, windows, options.NonInteractive, func(response string) elevationprotocol.Request {
		return elevationprotocol.NewRequest(profile, options, response, "", string(lang))
	})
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
