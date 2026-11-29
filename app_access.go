package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/assist"
	"github.com/Shallow-dusty/ssh-launchpad/internal/components"
	elevationprotocol "github.com/Shallow-dusty/ssh-launchpad/internal/elevation"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

type DesktopJoinPreview struct {
	Token           string                   `json:"token"`
	SessionID       string                   `json:"sessionId"`
	ExpiresAt       time.Time                `json:"expiresAt"`
	ExpectedTailnet string                   `json:"expectedTailnet"`
	FirewallPolicy  launchpad.FirewallPolicy `json:"firewallPolicy"`
	Components      []string                 `json:"components"`
	LogEndpoints    []string                 `json:"logEndpoints,omitempty"`
}

type DesktopJoinRequest struct {
	Token          string                   `json:"token"`
	Confirmed      bool                     `json:"confirmed"`
	Selection      []string                 `json:"selection"`
	FirewallPolicy launchpad.FirewallPolicy `json:"firewallPolicy"`
	WaitSeconds    int                      `json:"waitSeconds"`
	PlanDigest     string                   `json:"planDigest,omitempty"`
}

type DesktopComponentDefaults struct {
	IDs []string `json:"ids"`
}

const desktopJoinTTL = 15 * time.Minute

type desktopPrepared struct {
	join      assist.PreparedJoin
	deadline  time.Time
	plan      launchpad.Report
	selection []string
	firewall  launchpad.FirewallPolicy
}

func (a *App) ComponentDefaults() (DesktopComponentDefaults, error) {
	catalog, err := components.Embedded()
	if err != nil {
		return DesktopComponentDefaults{}, err
	}
	// Built-in optional capabilities use the same selection on all targets.
	// The independently distributed desktop application is never selected.
	ids, err := catalog.AssistComponents("windows/amd64")
	return DesktopComponentDefaults{IDs: ids}, err
}

func (a *App) PreviewAccessCode(code, publicHub string) (DesktopJoinPreview, error) {
	ctx, cancel := context.WithTimeout(a.assistContext(), 35*time.Second)
	defer cancel()
	p, err := a.assistJoiner(nil).Prepare(ctx, code, publicHub)
	if err != nil {
		return DesktopJoinPreview{}, err
	}
	return a.storePrepared(p)
}

func (a *App) ResumeAccessSession(id string) (DesktopJoinPreview, error) {
	p, err := a.assistJoiner(nil).Resume(id)
	if err != nil {
		return DesktopJoinPreview{}, err
	}
	return a.storePrepared(p)
}

func (a *App) storePrepared(p assist.PreparedJoin) (DesktopJoinPreview, error) {
	v := p.Preview()
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return DesktopJoinPreview{}, err
	}
	now := time.Now()
	deadline := now.Add(desktopJoinTTL)
	if !v.ExpiresAt.IsZero() && v.ExpiresAt.Before(deadline) {
		deadline = v.ExpiresAt
	}
	token := hex.EncodeToString(raw[:])
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.accessCodes == nil {
		a.accessCodes = map[string]desktopPrepared{}
	}
	for id, value := range a.accessCodes {
		if !now.Before(value.deadline) {
			delete(a.accessCodes, id)
		}
	}
	if len(a.accessCodes) >= 8 {
		return DesktopJoinPreview{}, errors.New("too many unconfirmed access codes; discard one or wait for it to expire")
	}
	a.accessCodes[token] = desktopPrepared{join: p, deadline: deadline}
	return DesktopJoinPreview{token, v.SessionID, v.ExpiresAt, v.ExpectedTailnet, v.FirewallPolicy, v.Components, v.LogEndpoints}, nil
}

func (a *App) DiscardAccessCode(token string) {
	a.mu.Lock()
	delete(a.accessCodes, token)
	a.mu.Unlock()
}

func (a *App) RunAccessSession(request DesktopJoinRequest) (launchpad.Report, error) {
	if !request.Confirmed {
		return desktopAccessFailure(launchpad.StageJoin, "", launchpad.ExitConfirmationRequired, launchpad.ReasonConfirmationRequired, "Confirm the selected components before applying the assist session."), nil
	}
	if request.WaitSeconds < 0 || request.WaitSeconds > int(launchpad.MaxHumanWait/time.Second) || request.Selection == nil {
		return desktopAccessFailure(launchpad.StageJoin, "", launchpad.ExitInvalidProfile, launchpad.ReasonInvalidProfile, "Choose the components and a valid approval wait."), nil
	}
	a.mu.Lock()
	prepared, ok := a.accessCodes[request.Token]
	if request.PlanDigest != "" {
		delete(a.accessCodes, request.Token)
	}
	a.mu.Unlock()
	if !ok || !time.Now().Before(prepared.deadline) {
		return desktopAccessFailure(launchpad.StageJoin, "", launchpad.ExitInvalidProfile, launchpad.ReasonInvalidProfile, "The reviewed access code is no longer available; resume or request a new one."), nil
	}
	p, err := prepared.join.WithSelection(request.Selection, request.FirewallPolicy, "")
	if err != nil {
		return desktopAccessFailure(launchpad.StageJoin, prepared.join.Preview().SessionID, launchpad.ExitInvalidProfile, launchpad.ReasonInvalidProfile, err.Error()), nil
	}
	ctx := a.assistContext()
	j := a.assistJoiner(nil)
	if request.PlanDigest == "" {
		j.ReviewOverride = a.reviewDesktopAssistPlan
		report, err := j.Plan(ctx, p)
		if err == nil && report.Success && report.Plan != nil && report.Plan.Digest != "" && !report.Plan.RequiresPrivilegedReview && len(report.Plan.Blockers) == 0 {
			prepared.plan, prepared.selection, prepared.firewall = report, slices.Clone(request.Selection), request.FirewallPolicy
			a.mu.Lock()
			if _, live := a.accessCodes[request.Token]; live {
				a.accessCodes[request.Token] = prepared
			}
			a.mu.Unlock()
		}
		if err != nil && report.Error == "" {
			report.Error = err.Error()
		}
		return report, nil
	}
	if prepared.plan.Plan == nil || prepared.plan.Plan.Digest != request.PlanDigest ||
		!slices.Equal(prepared.selection, request.Selection) || prepared.firewall != request.FirewallPolicy {
		return desktopAccessFailure(launchpad.StageJoin, p.Preview().SessionID, launchpad.ExitConfirmationRequired, launchpad.ReasonPlanChanged, "Review and confirm the current access session plan."), nil
	}
	j.ReviewOverride = func(context.Context, *launchpad.Engine, launchpad.Profile, string) (launchpad.Report, error) {
		return prepared.plan, nil
	}
	j.ApplyOverride = func(ctx context.Context, engine *launchpad.Engine, profile launchpad.Profile, opts launchpad.ApplyOptions) (launchpad.Report, error) {
		if prepared.plan.Plan.ReviewedWithElevation && runtime.GOOS == "windows" && !launchpad.CurrentProcessElevated(ctx) {
			return a.runDesktopAssistHelper(ctx, launchpad.StageJoin, opts.SessionID, func(response string) (elevationprotocol.Request, error) {
				req := elevationprotocol.NewRequest(profile, opts, response, "", "")
				req.Operation = launchpad.StageJoin
				target, err := launchpad.CurrentWindowsTarget()
				req.WindowsTarget = target
				return req, err
			})
		}
		return engine.ApplySession(ctx, profile, opts)
	}
	report, runErr := j.Run(ctx, p, launchpad.ApplyOptions{
		Confirmed: true, ExpectedPlanDigest: request.PlanDigest, AutoRollback: true, WaitHuman: time.Duration(request.WaitSeconds) * time.Second,
	})
	if runErr != nil && report.Error == "" {
		report.Error = runErr.Error()
	}
	return report, nil
}

func (a *App) RevokeAccessSession(id string, confirmed, logout bool) (launchpad.Report, error) {
	j := a.assistJoiner(nil)
	j.RevokeOverride = func(ctx context.Context, id string, opts launchpad.RevokeOptions) (launchpad.Report, error) {
		report, err := a.engine.Executor.Revoke(ctx, id, opts)
		if report.ExitCode != launchpad.ExitNeedsElevation || runtime.GOOS != "windows" {
			return report, err
		}
		return a.runDesktopAssistHelper(ctx, launchpad.StageRevoke, id, func(path string) (elevationprotocol.Request, error) {
			return elevationprotocol.NewRevokeRequest(id, opts, path, ""), nil
		})
	}
	report, err := j.Revoke(a.assistContext(), id, launchpad.RevokeOptions{
		Confirmed: confirmed, Logout: logout,
	})
	if err != nil && report.Error == "" {
		report.Error = err.Error()
	}
	return report, nil
}

func (a *App) assistContext() context.Context {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.ctx == nil {
		return context.Background()
	}
	return a.ctx
}

func (a *App) assistJoiner(apply func(context.Context, *launchpad.Engine, launchpad.Profile, launchpad.ApplyOptions) (launchpad.Report, error)) assist.Joiner {
	return assist.Joiner{Engine: a.engine, ApplyOverride: apply}
}

func (a *App) reviewDesktopAssistPlan(ctx context.Context, engine *launchpad.Engine, profile launchpad.Profile, sessionID string) (launchpad.Report, error) {
	report, err := engine.PlanSession(ctx, profile, sessionID)
	if err != nil || report.Plan == nil || report.Plan.ReviewedWithElevation || report.Plan.NoChanges ||
		(len(report.Plan.Blockers) != 0 && !report.Plan.RequiresPrivilegedReview) {
		return report, err
	}
	if runtime.GOOS != "windows" {
		return launchpad.ApplyPermissionReport(report, sessionID)
	}
	return a.runDesktopAssistHelper(ctx, launchpad.StagePlan, sessionID, func(response string) (elevationprotocol.Request, error) {
		req := elevationprotocol.NewPlanRequest(profile, sessionID, response, "", "")
		target, err := launchpad.CurrentWindowsTarget()
		req.WindowsTarget = target
		return req, err
	})
}

func (a *App) runDesktopAssistHelper(ctx context.Context, stage launchpad.Stage, id string, newRequest func(string) (elevationprotocol.Request, error)) (launchpad.Report, error) {
	fail := func(err error) (launchpad.Report, error) {
		return desktopAccessFailure(stage, id, launchpad.ExitNeedsElevation, launchpad.ReasonElevationRequired, err.Error()), err
	}
	root, err := jobRoot()
	if err != nil {
		return fail(err)
	}
	directory, err := os.MkdirTemp(root, "assist-")
	if err != nil {
		return fail(err)
	}
	defer os.RemoveAll(directory)
	response := filepath.Join(directory, "response.json")
	if err := elevationprotocol.PrecreateFile(response); err != nil {
		return fail(err)
	}
	req, err := newRequest(response)
	if err != nil {
		return fail(err)
	}
	path := filepath.Join(directory, "request.json")
	digest, err := elevationprotocol.WriteRequest(path, req)
	if err != nil {
		return fail(err)
	}
	executable, err := os.Executable()
	if err != nil {
		return fail(err)
	}
	launchErr := launchElevatedHelper(ctx, executable, path, digest)
	result, err := elevationprotocol.ReadResponse(response)
	if err != nil {
		if launchErr != nil {
			return fail(launchErr)
		}
		return fail(err)
	}
	if result.Error != "" {
		return result.Report, errors.New(result.Error)
	}
	return result.Report, nil
}

func desktopAccessFailure(stage launchpad.Stage, session string, code int, reason launchpad.FailureReason, message string) launchpad.Report {
	now := time.Now().UTC()
	return launchpad.Report{SchemaVersion: launchpad.SchemaVersion, Version: launchpad.Version, Stage: stage, SessionID: session,
		Started: now, Finished: now, ExitCode: code, ReasonCode: reason, Error: message}
}
