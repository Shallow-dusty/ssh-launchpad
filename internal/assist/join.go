package assist

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/components"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
	"github.com/Shallow-dusty/ssh-launchpad/internal/telemetry"
	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

type Joiner struct {
	Engine     *launchpad.Engine
	StateDir   string
	PublicHTTP *http.Client
	Roots      *x509.CertPool
	Now        func() time.Time
	// The caller may supply a previously displayed plan; Apply still re-plans
	// under the mutation lock and requires that plan's digest.
	ReviewOverride func(context.Context, *launchpad.Engine, launchpad.Profile, string) (launchpad.Report, error)
	// If supplied, the caller owns the privileged Apply or Revoke hop.
	ApplyOverride  func(context.Context, *launchpad.Engine, launchpad.Profile, launchpad.ApplyOptions) (launchpad.Report, error)
	RevokeOverride func(context.Context, string, launchpad.RevokeOptions) (launchpad.Report, error)
	Feedback       func(*telemetry.Recorder, launchpad.Report) (string, error)
}

type JoinPreview struct {
	SessionID       string                   `json:"sessionId"`
	ExpiresAt       time.Time                `json:"expiresAt"`
	Components      []string                 `json:"components"`
	ExpectedTailnet string                   `json:"expectedTailnet"`
	FirewallPolicy  launchpad.FirewallPolicy `json:"firewallPolicy"`
	LogEndpoints    []string                 `json:"logEndpoints,omitempty"`
}

type PreparedJoin struct {
	id        string
	expires   time.Time
	profile   launchpad.Profile
	telemetry ticket.Telemetry
	code      ticket.Code
	publicHub string
}

func (p PreparedJoin) String() string   { return "<prepared assist session>" }
func (p PreparedJoin) GoString() string { return "<prepared assist session>" }

type GuestRecord struct {
	SessionID   string            `json:"sessionId"`
	Profile     launchpad.Profile `json:"profile"`
	Telemetry   ticket.Telemetry  `json:"telemetry"`
	Status      string            `json:"status"`
	HadManifest bool              `json:"hadManifest"`
	Device      *SessionDevice    `json:"device,omitempty"`
}

func (j Joiner) now() time.Time {
	if j.Now != nil {
		return j.Now().UTC()
	}
	return time.Now().UTC()
}

func (j Joiner) engine() *launchpad.Engine {
	if j.Engine == nil {
		return launchpad.NewEngine(nil)
	}
	engine := *j.Engine
	return &engine
}

func (j Joiner) Prepare(ctx context.Context, accessCode, hub string) (PreparedJoin, error) {
	code, err := ticket.ParseCode(accessCode)
	if err != nil {
		return PreparedJoin{}, err
	}
	if code.HubURL() != "" {
		if hub != "" {
			origin, err := ensureHTTPSOrigin(hub)
			if err != nil || code.HubURL() != origin {
				return PreparedJoin{}, errors.New("explicit Hub does not match the access code's HTTPS origin")
			}
		}
		hub = code.HubURL()
	}
	client, err := ticket.NewClient(hub, j.PublicHTTP)
	if err != nil {
		return PreparedJoin{}, err
	}
	payload, err := client.Redeem(ctx, code, j.now())
	if err != nil {
		return PreparedJoin{}, err
	}
	profile := payload.Profile
	if profile.Transport.Mode != "tailnet" || profile.Exposure.Mode != "tailnet" || profile.Transport.ExpectedTailnet == "" ||
		len(profile.SSH.PublicKeys) == 0 || profile.SSH.AdminAccessMode == launchpad.AdminShared {
		return PreparedJoin{}, errors.New("assist ticket must request target-user, public-key and Tailnet-only onboarding")
	}
	profile.Name = "assist-" + payload.SessionID
	profile.Advanced = launchpad.DefaultProfile().Advanced
	profile.Download = launchpad.DefaultProfile().Download
	profile.Safety = launchpad.DefaultProfile().Safety
	profile.Labels = nil
	if runtime.GOOS == "linux" {
		profile.Download.Strategy = "package-manager"
	}
	profile.Components = slices.Clone(payload.Components)
	if runtime.GOOS == "darwin" && profile.Exposure.FirewallPolicy == launchpad.FirewallScopedAssist {
		// The macOS provider cannot express CIDR rules; always surface this
		// selected local policy in the pre-confirmation view.
		profile.Exposure.FirewallPolicy = launchpad.FirewallNone
	}
	p := PreparedJoin{id: payload.SessionID, expires: payload.ExpiresAt, profile: profile,
		telemetry: payload.Telemetry, code: code, publicHub: hub}
	if p.profile.HasComponent(components.Telemetry) {
		for _, endpoint := range p.telemetry.LogEndpoints {
			if _, err := telemetry.NewClient(endpoint, p.telemetry.LogEndpointAddresses, j.Roots); err != nil {
				return PreparedJoin{}, errors.New("invalid private telemetry endpoint in access code")
			}
		}
	}
	return p, nil
}

func (p PreparedJoin) Preview() JoinPreview {
	return JoinPreview{SessionID: p.id, ExpiresAt: p.expires, Components: slices.Clone(p.profile.Components),
		ExpectedTailnet: p.profile.Transport.ExpectedTailnet, FirewallPolicy: p.profile.Exposure.FirewallPolicy,
		LogEndpoints: slices.Clone(p.telemetry.LogEndpoints)}
}

func (p PreparedJoin) WithSelection(selection []string, firewall launchpad.FirewallPolicy, offlineDir string) (PreparedJoin, error) {
	if selection != nil {
		if err := components.ValidateSelection(selection); err != nil {
			return PreparedJoin{}, err
		}
		for _, selected := range selection {
			if !slices.Contains(p.profile.Components, selected) {
				return PreparedJoin{}, errors.New("selection may only remove components from the reviewed ticket")
			}
		}
		p.profile.Components = slices.Clone(selection)
	}
	if firewall != "" {
		p.profile.Exposure.FirewallPolicy = firewall
	}
	if offlineDir != "" {
		dir, err := filepath.Abs(offlineDir)
		if err != nil {
			return PreparedJoin{}, errors.New("invalid local offline cache path")
		}
		p.profile.Download.OfflineDir = dir
	}
	if !p.profile.HasComponent(components.Tailscale) {
		p.profile.Transport.AuthKey = ""
	}
	if err := p.profile.Validate(); err != nil {
		return PreparedJoin{}, errors.New("invalid local assist component or firewall selection")
	}
	return p, nil
}

func (j Joiner) Resume(id string) (PreparedJoin, error) {
	record, _, err := j.loadGuest(id)
	if err != nil {
		return PreparedJoin{}, err
	}
	if record.Status == "revoked" {
		return PreparedJoin{}, errors.New("this assist session has been revoked")
	}
	return PreparedJoin{id: id, profile: record.Profile, telemetry: record.Telemetry}, nil
}

func (j Joiner) loadGuest(id string) (GuestRecord, string, error) {
	path, err := statePath(j.StateDir, id, "guest")
	if err != nil {
		return GuestRecord{}, "", err
	}
	var result GuestRecord
	if err := readState(path, &result); err != nil {
		return GuestRecord{}, path, err
	}
	if result.SessionID != id || result.Profile.Validate() != nil ||
		result.Profile.Transport.AuthKey != "" || result.Telemetry.PrejoinUploadToken != "" {
		return GuestRecord{}, path, errors.New("invalid local guest session state")
	}
	return result, path, nil
}

func (j Joiner) Plan(ctx context.Context, p PreparedJoin) (launchpad.Report, error) {
	engine := j.engine()
	var report launchpad.Report
	var err error
	if j.ReviewOverride != nil {
		report, err = j.ReviewOverride(ctx, engine, p.profile, p.id)
	} else {
		report, err = engine.PlanSession(ctx, p.profile, p.id)
	}
	report.SessionID = p.id
	return report, err
}

func (j Joiner) Run(ctx context.Context, p PreparedJoin, options launchpad.ApplyOptions) (launchpad.Report, error) {
	engine := j.engine()
	start := j.now()
	if !p.expires.IsZero() && !start.Before(p.expires) {
		return joinFailure(p.id, launchpad.ExitInvalidProfile, ticket.ErrExpired)
	}
	planReport, err := j.Plan(ctx, p)
	if err != nil || planReport.Plan == nil {
		return planReport, err
	}
	planReport.SessionID = p.id
	if !options.Confirmed {
		return planReport, nil
	}
	if options.ExpectedPlanDigest != "" && options.ExpectedPlanDigest != planReport.Plan.Digest {
		report, err := joinFailure(p.id, launchpad.ExitConfirmationRequired, errors.New("session plan changed; review the current plan"))
		report.Plan, report.ReasonCode = planReport.Plan, launchpad.ReasonPlanChanged
		return report, err
	}
	if len(planReport.Plan.Blockers) != 0 && !planReport.Plan.RequiresPrivilegedReview {
		err := errors.New("Join is blocked: " + strings.Join(planReport.Plan.Blockers, " "))
		report, _ := assistFailure(launchpad.StageJoin, p.id, launchpad.ExitVerificationFailed, err)
		report.Plan, report.Snapshot, report.ReasonCode = planReport.Plan, planReport.Snapshot, launchpad.ReasonVerificationFailed
		if report.Snapshot == nil || !report.Snapshot.Tailscale.Online {
			j.sendPrejoinFailure(ctx, p, "failed", report.Error)
		}
		return report, err
	}
	record, path, err := j.loadGuest(p.id)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return joinFailure(p.id, launchpad.ExitInvalidProfile, err)
	}
	if record.Status == "revoked" {
		return joinFailure(p.id, launchpad.ExitInvalidProfile, errors.New("session is already revoked"))
	}
	record.SessionID, record.Profile, record.Telemetry = p.id, p.profile, p.telemetry
	record.Profile.Transport.AuthKey = ""
	record.Telemetry.PrejoinUploadToken = ""
	record.Status = "in_progress"
	if err := writeState(path, record); err != nil {
		return joinFailure(p.id, launchpad.ExitPartialFailure, err)
	}
	tailnetOnline := planReport.Snapshot != nil && planReport.Snapshot.Tailscale.Online
	options.SessionID, options.ExpectedPlanDigest = p.id, planReport.Plan.Digest
	recorder, clients := j.telemetryFor(p, path, planReport.Snapshot)
	capturedEvents := 0
	var cancelReplay context.CancelFunc
	var replayDone <-chan struct{}
	startReplay := func() {
		if len(clients) == 0 || recorder == nil || cancelReplay != nil {
			return
		}
		sendCtx, cancel := context.WithCancel(ctx)
		cancelReplay = cancel
		done := make(chan struct{})
		replayDone = done
		go func() {
			defer close(done)
			recorder.ReplayUntilCancelled(sendCtx, clients[0], 2*time.Second)
		}()
	}
	if recorder != nil {
		prior := engine.Executor.Sink
		engine.Executor.Sink = func(evt launchpad.Event) {
			_ = recorder.Record(evt)
			capturedEvents++
			if evt.ActionID == "authenticate-tailscale" && evt.Kind == "completed" {
				tailnetOnline = true
				startReplay()
			}
			if prior != nil {
				prior(evt)
			}
		}
		if tailnetOnline {
			startReplay()
		}
	}
	var report launchpad.Report
	if j.ApplyOverride == nil {
		report, err = engine.ApplySession(ctx, p.profile, options)
	} else {
		report, err = j.ApplyOverride(ctx, engine, p.profile, options)
	}
	if recorder != nil && capturedEvents == 0 {
		for _, evt := range report.Events {
			_ = recorder.Record(evt)
		}
	}
	if cancelReplay != nil {
		cancelReplay()
		<-replayDone
	}
	report.SessionID = p.id
	if report.ManifestPath != "" {
		record.HadManifest = true
	}
	if report.SessionTransport != nil {
		t := report.SessionTransport
		tailnetOnline = true
		record.Device = &SessionDevice{SessionID: p.id, TailnetIP: t.IP, NodeID: t.NodeID, Tailnet: t.Tailnet, JoinedBySession: true}
	}
	if err == nil && report.Success && !rebootRequired(report) {
		verified, verifyErr := engine.Verify(ctx, p.profile)
		report.Snapshot, report.Connection, report.FirewallConfidence = verified.Snapshot, verified.Connection, verified.FirewallConfidence
		if verifyErr != nil {
			report.Success, report.ExitCode, report.Error, report.ReasonCode = false, verified.ExitCode, verified.Error, verified.ReasonCode
		}
		err = verifyErr
		tailnetOnline = tailnetOnline || (verified.Snapshot != nil && verified.Snapshot.Tailscale.Online)
	}
	terminal := "ready"
	switch {
	case report.HumanAction != nil:
		terminal = "needs_human_action"
	case rebootRequired(report):
		terminal = "reboot_required"
	case !report.Success || err != nil:
		terminal = "failed"
	}
	record.Status = terminal
	if stateErr := writeState(path, record); stateErr != nil {
		report.Warnings = append(report.Warnings, "Could not update the local session state; system recovery uses the protected manifest.")
		if err == nil {
			err = stateErr
			report.Success, report.ExitCode, report.ReasonCode, report.Error = false, launchpad.ExitPartialFailure, launchpad.ReasonExecutionFailed, stateErr.Error()
			terminal = "failed"
		}
	}
	if recorder != nil {
		j.finishTelemetry(ctx, p, record, &report, recorder, clients, tailnetOnline, terminal)
	}
	return report, err
}

func rebootRequired(report launchpad.Report) bool {
	for _, result := range report.Results {
		if result.RebootRequired {
			return true
		}
	}
	return false
}

func (j Joiner) telemetryFor(p PreparedJoin, path string, snapshot *launchpad.Snapshot) (*telemetry.Recorder, []*telemetry.Client) {
	if !p.profile.HasComponent(components.Telemetry) {
		return nil, nil
	}
	var clients []*telemetry.Client
	for _, endpoint := range p.telemetry.LogEndpoints {
		if client, err := telemetry.NewClient(endpoint, p.telemetry.LogEndpointAddresses, j.Roots); err == nil {
			clients = append(clients, client)
		}
	}
	secrets := []string{p.profile.Transport.AuthKey, p.telemetry.PrejoinUploadToken}
	if snapshot != nil {
		secrets = append(secrets, snapshot.Hostname, snapshot.TargetUser)
	}
	recorder, err := telemetry.OpenRecorder(filepath.Join(filepath.Dir(path), "outbox"), p.id, secrets...)
	if err != nil {
		recorder, _ = telemetry.OpenRecorder("", p.id, secrets...)
	}
	return recorder, clients
}

func (j Joiner) finishTelemetry(ctx context.Context, p PreparedJoin, record GuestRecord, report *launchpad.Report, rec *telemetry.Recorder, clients []*telemetry.Client, online bool, terminal string) {
	message := terminal
	if report.HumanAction != nil {
		message = report.HumanAction.Instruction
	} else if report.Error != "" {
		message = report.Error
	}
	if !online && terminal != "ready" {
		j.sendPrejoinFailure(ctx, p, terminal, message)
	}
	if online && len(clients) > 0 {
		upload := func(client *telemetry.Client) error {
			uploadCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			files, err := rec.Artifacts(*report)
			if err != nil {
				return err
			}
			if report.Connection != nil {
				connection, err := telemetry.ConnectionArtifacts(*report.Connection)
				if err != nil {
					return err
				}
				files = append(files, connection...)
			}
			if record.Device != nil {
				body, err := json.Marshal(record.Device)
				if err != nil {
					return err
				}
				files = append(files, telemetry.Artifact{Name: "manifest.json", Data: body})
			}
			if err := rec.Upload(uploadCtx, client, files); err != nil {
				return err
			}
			if err := rec.Record(launchpad.Event{Timestamp: j.now(), Stage: launchpad.StageJoin, Kind: terminal, Message: message}); err != nil {
				return err
			}
			return rec.Flush(uploadCtx, client)
		}
		delivered := false
		for _, client := range clients {
			if err := upload(client); err == nil {
				delivered = true
				break
			}
		}
		if delivered && terminal == "ready" {
			return
		}
		if !delivered {
			report.Warnings = append(report.Warnings, "The private Hub did not acknowledge the complete session artifacts. The local outbox is retained.")
		}
	} else {
		_ = rec.Record(launchpad.Event{Timestamp: j.now(), Stage: launchpad.StageJoin, Kind: terminal, Message: message})
	}
	if terminal != "ready" {
		export := j.Feedback
		if export == nil {
			export = func(rec *telemetry.Recorder, r launchpad.Report) (string, error) { return rec.ExportDesktopFeedback(r) }
		}
		if path, err := export(rec, *report); err == nil {
			report.FeedbackPath = path
		}
	}
}

func (j Joiner) sendPrejoinFailure(ctx context.Context, p PreparedJoin, terminal, message string) {
	if !p.profile.HasComponent(components.Telemetry) || p.telemetry.PrejoinUploadToken == "" {
		return
	}
	if client, err := ticket.NewClient(p.publicHub, j.PublicHTTP); err == nil {
		send, cancel := context.WithTimeout(context.WithoutCancel(ctx), 6*time.Second)
		defer cancel()
		notice := fmt.Sprintf("%s: %s", terminal, telemetry.SanitizeSummary(message, p.profile.Transport.AuthKey, p.telemetry.PrejoinUploadToken))
		_ = client.SendPrejoinError(send, p.code, p.telemetry.PrejoinUploadToken, notice)
	}
}

func joinFailure(id string, code int, err error) (launchpad.Report, error) {
	return assistFailure(launchpad.StageJoin, id, code, err)
}

func assistFailure(stage launchpad.Stage, id string, code int, err error) (launchpad.Report, error) {
	now := time.Now().UTC()
	return launchpad.Report{SchemaVersion: launchpad.SchemaVersion, Version: launchpad.Version, SessionID: id,
		Stage: stage, ExitCode: code, Started: now, Finished: now, Error: err.Error()}, err
}

func (j Joiner) Revoke(ctx context.Context, id string, options launchpad.RevokeOptions) (launchpad.Report, error) {
	if !options.Confirmed {
		return assistFailure(launchpad.StageRevoke, id, launchpad.ExitConfirmationRequired, errors.New("confirm session removal with --yes"))
	}
	revoke := j.RevokeOverride
	if revoke == nil {
		revoke = j.engine().Executor.Revoke
	}
	record, path, err := j.loadGuest(id)
	if errors.Is(err, os.ErrNotExist) {
		// The protected system manifest remains usable if the desktop account
		// or its per-user metadata is unavailable during recovery.
		return revoke(ctx, id, options)
	}
	if err != nil {
		return assistFailure(launchpad.StageRevoke, id, launchpad.ExitInvalidProfile, err)
	}
	report := launchpad.Report{SchemaVersion: launchpad.SchemaVersion, Version: launchpad.Version, SessionID: id, Stage: launchpad.StageRevoke, Success: true, Finished: j.now()}
	if record.HadManifest || record.Status == "in_progress" {
		options.DeferLogout = options.Logout
		report, err = revoke(ctx, id, options)
		if err != nil {
			return report, err
		}
	}
	rec, clients := j.telemetryFor(PreparedJoin{id: id, profile: record.Profile, telemetry: record.Telemetry}, path, nil)
	if rec != nil && record.Status != "revoked" {
		_ = rec.Record(launchpad.Event{Timestamp: j.now(), Stage: launchpad.StageRevoke, Kind: "revoked", Message: "Session access revoked."})
		if len(clients) > 0 {
			notifyCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			if err := rec.Flush(notifyCtx, clients[0]); err != nil {
				report.Warnings = append(report.Warnings, "The private Hub did not receive the revoked event; it remains in the outbox.")
			}
			cancel()
		}
	}
	record.Status = "revoked"
	if err := writeState(path, record); err != nil {
		return assistFailure(launchpad.StageRevoke, id, launchpad.ExitPartialFailure, err)
	}
	if report.PendingLogout && options.Logout {
		options.DeferLogout, options.LogoutOnly = false, true
		finished, err := revoke(ctx, id, options)
		finished.Warnings = append(report.Warnings, finished.Warnings...)
		finished.Events = append(report.Events, finished.Events...)
		finished.Results = append(report.Results, finished.Results...)
		return finished, err
	}
	return report, nil
}
