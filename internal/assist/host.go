package assist

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/components"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
	"github.com/Shallow-dusty/ssh-launchpad/internal/tailscaleapi"
	"github.com/Shallow-dusty/ssh-launchpad/internal/telemetry"
	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

type Controller struct {
	PrivateHub string
	PublicHub  string
	Addresses  map[string]string
	StateDir   string
	Roots      *x509.CertPool
	Keys       tailscaleapi.KeyProvider
	OAuth      *tailscaleapi.OAuth
	Now        func() time.Time
}

type HostRecord struct {
	Version         int            `json:"version"`
	SessionID       string         `json:"sessionId"`
	TicketID        string         `json:"ticketId"`
	PrivateHub      string         `json:"privateHub"`
	PublicHub       string         `json:"publicHub"`
	ExpiresAt       time.Time      `json:"expiresAt"`
	ExpectedTailnet string         `json:"expectedTailnet"`
	OAuthTag        string         `json:"oauthTag,omitempty"`
	Closed          bool           `json:"closed"`
	Device          *SessionDevice `json:"device,omitempty"`
}

type SessionDevice struct {
	SessionID       string `json:"sessionId"`
	TailnetIP       string `json:"tailnetIp,omitempty"`
	NodeID          string `json:"nodeId,omitempty"`
	Tailnet         string `json:"tailnet,omitempty"`
	JoinedBySession bool   `json:"tailscaleJoinedBySession"`
}

type CreateResult struct {
	SessionID    string            `json:"sessionId"`
	TicketID     string            `json:"ticketId"`
	AccessCode   string            `json:"accessCode"`
	ShortCode    string            `json:"shortCode"`
	ExpiresAt    time.Time         `json:"expiresAt"`
	DashboardURL string            `json:"dashboardUrl"`
	Commands     map[string]string `json:"commands"`
}

type HostStatus struct {
	SessionID    string                    `json:"sessionId"`
	State        string                    `json:"state"`
	Step         string                    `json:"step,omitempty"`
	Message      string                    `json:"message,omitempty"`
	Connection   *launchpad.ConnectionInfo `json:"connection,omitempty"`
	DashboardURL string                    `json:"dashboardUrl"`
}

func (h Controller) time() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

func (h Controller) Create(ctx context.Context, profile launchpad.Profile, selection []string, ttl time.Duration) (CreateResult, error) {
	private, err := ensureHTTPSOrigin(h.PrivateHub)
	if err != nil {
		return CreateResult{}, err
	}
	public, err := ensureHTTPSOrigin(h.PublicHub)
	if err != nil {
		return CreateResult{}, err
	}
	if private == public {
		return CreateResult{}, errors.New("controller requires separate private and public Hub origins")
	}
	if ttl < ticket.MinTTL || ttl > ticket.MaxTTL || profile.SSH.PasswordAuthentication || len(profile.SSH.PublicKeys) == 0 ||
		profile.Transport.Mode != "tailnet" || profile.Exposure.Mode != "tailnet" || profile.Transport.ExpectedTailnet == "" {
		return CreateResult{}, errors.New("assist creation requires a valid TTL, controller public key and expected Tailnet")
	}
	if len(selection) == 0 {
		catalog, err := components.Embedded()
		if err != nil {
			return CreateResult{}, err
		}
		arch := runtime.GOARCH
		selection, err = catalog.AssistComponents("linux/" + arch)
		if err != nil {
			return CreateResult{}, err
		}
	}
	if err := components.ValidateSelection(selection); err != nil {
		return CreateResult{}, err
	}
	if h.Keys != nil && !slices.Contains(selection, components.Tailscale) {
		return CreateResult{}, errors.New("issuing a new auth key requires selecting Tailscale")
	}
	profile.Transport.AuthKey = ""
	profile.Components = slices.Clone(selection)
	profile.Advanced = launchpad.DefaultProfile().Advanced
	if err := profile.Validate(); err != nil {
		return CreateResult{}, errors.New("invalid controller assist profile")
	}
	// Remote tickets cannot choose privilege-sensitive local file paths.
	profile.Download = launchpad.DefaultProfile().Download
	profile.Safety = launchpad.DefaultProfile().Safety
	profile.Labels = nil
	code, err := ticket.NewCode()
	if err != nil {
		return CreateResult{}, err
	}
	now := h.time()
	session := now.Format("20060102T150405Z") + "-" + strings.ToLower(code.ID)
	profile.Name = "assist-" + session
	if h.Keys != nil {
		profile.Transport.AuthKey, err = h.Keys.Issue(ctx, session, ttl)
		if err != nil {
			return CreateResult{}, err
		}
	}
	var destination ticket.Telemetry
	if slices.Contains(selection, components.Telemetry) {
		destination.LogEndpoints = []string{private + "/events"}
		destination.LogEndpointAddresses = h.Addresses
		destination.PrejoinUploadToken, err = ticket.NewPrejoinToken()
		if err != nil {
			return CreateResult{}, err
		}
	}
	httpClient, err := telemetry.HTTPSClient(h.Addresses, h.Roots)
	if err != nil {
		return CreateResult{}, err
	}
	manager, err := ticket.NewClient(private, httpClient)
	if err != nil {
		return CreateResult{}, err
	}
	reply, err := manager.Create(ctx, code, ticket.Payload{
		Version: ticket.Version, SessionID: session, CreatedAt: now, ExpiresAt: now.Add(ttl), Preset: "assist",
		Components: selection, Profile: profile, Telemetry: destination,
	}, now)
	if err != nil {
		return CreateResult{}, err
	}
	record := HostRecord{Version: 1, SessionID: session, TicketID: code.ID, PrivateHub: private, PublicHub: public,
		ExpiresAt: reply.ExpiresAt, ExpectedTailnet: profile.Transport.ExpectedTailnet}
	if h.OAuth != nil {
		record.OAuthTag = h.OAuth.Tag()
	}
	path, err := statePath(h.StateDir, session, "host")
	if err == nil {
		err = writeState(path, record)
	}
	if err != nil {
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return CreateResult{}, errors.Join(fmt.Errorf("persist controller session: %w", err), manager.Delete(recovery, code.ID))
	}
	short, err := code.Short()
	if err != nil {
		return CreateResult{}, err
	}
	uri, err := code.URI(public)
	if err != nil {
		return CreateResult{}, err
	}
	commands := map[string]string{
		"windows": "ssh-launchpad.exe join --yes \"" + uri + "\"",
		"macos":   "ssh-launchpad join --yes '" + uri + "'",
		"linux":   "ssh-launchpad join --yes '" + uri + "'",
	}
	return CreateResult{session, code.ID, uri, short, reply.ExpiresAt, private + "/", commands}, nil
}

func (h Controller) Load(id string) (HostRecord, error) {
	path, err := statePath(h.StateDir, id, "host")
	if err != nil {
		return HostRecord{}, err
	}
	var record HostRecord
	if err := readState(path, &record); err != nil {
		return HostRecord{}, err
	}
	if record.SessionID != id || record.Version != 1 || !ticket.ValidID(record.TicketID) {
		return HostRecord{}, errors.New("invalid controller session record")
	}
	return record, nil
}

func (h Controller) Wait(ctx context.Context, id, rawCode string, progress func(HostStatus)) (HostStatus, error) {
	record, err := h.Load(id)
	if err != nil {
		return HostStatus{}, err
	}
	if record.Closed {
		return HostStatus{SessionID: id, State: "closed"}, nil
	}
	var code ticket.Code
	if rawCode != "" {
		code, err = ticket.ParseCode(rawCode)
		if err != nil || code.ID != record.TicketID || (code.HubURL() != "" && code.HubURL() != record.PublicHub) {
			return HostStatus{}, errors.New("access code does not match this local controller session")
		}
	}
	client, err := telemetry.NewClient(record.PrivateHub+"/events", h.Addresses, h.Roots)
	if err != nil {
		return HostStatus{}, err
	}
	status := HostStatus{SessionID: id, State: "pending", DashboardURL: record.PrivateHub + "/"}
	after := ""
	for {
		reply, err := client.Wait(ctx, id, after, 15*time.Second)
		if err != nil {
			return status, err
		}
		switch {
		case reply.PrejoinError != nil && (reply.Latest == nil || reply.Latest.Kind != "ready"):
			status.State, status.Message = "prejoin_error", "Target reported an encrypted error before joining the Tailnet."
			if rawCode != "" {
				status.Message, err = code.DecryptPrejoinSummary(*reply.PrejoinError)
				if err != nil {
					return status, errors.New("prejoin summary failed authentication")
				}
				status.Message = telemetry.SanitizeSummary(status.Message)
			}
			return status, nil
		case reply.Latest != nil:
			event := reply.Latest
			status.Step, status.Message = event.Step, event.Message
			switch event.Kind {
			case "ready":
				status.State = "ready"
				if slices.Contains(reply.Artifacts, "connection.json") {
					raw, err := client.GetArtifact(ctx, id, "connection.json")
					if err != nil {
						return status, err
					}
					connection, err := parseConnection(raw)
					if err != nil {
						return status, err
					}
					status.Connection = &connection
				}
				if slices.Contains(reply.Artifacts, "manifest.json") {
					body, err := client.GetArtifact(ctx, id, "manifest.json")
					if err != nil {
						return status, err
					}
					var device SessionDevice
					if json.Unmarshal(body, &device) == nil && device.SessionID == id &&
						device.JoinedBySession && device.NodeID != "" && tailscaleapi.IsTailnetIP(device.TailnetIP) {
						record.Device = &device
						if err := h.saveRecord(record); err != nil {
							return status, err
						}
					}
				}
				return status, nil
			case "failed", "revoked", "needs_human_action", "reboot_required":
				status.State = event.Kind
				return status, nil
			default:
				status.State = "running"
			}
		case reply.TicketState != "":
			status.State = reply.TicketState
		}
		if reply.Revision != after && progress != nil {
			progress(status)
		}
		after = reply.Revision
		if status.State == "revoked" || (h.time().After(record.ExpiresAt) && reply.Latest == nil) {
			if status.State != "revoked" {
				status.State = "expired"
			}
			return status, nil
		}
	}
}

func (h Controller) saveRecord(record HostRecord) error {
	path, err := statePath(h.StateDir, record.SessionID, "host")
	if err != nil {
		return err
	}
	return writeState(path, record)
}

func (h Controller) Close(ctx context.Context, id string, deleteDevice bool) (HostRecord, error) {
	record, err := h.Load(id)
	if err != nil || record.Closed {
		return record, err
	}
	httpClient, err := telemetry.HTTPSClient(h.Addresses, h.Roots)
	if err != nil {
		return record, err
	}
	manager, err := ticket.NewClient(record.PrivateHub, httpClient)
	if err != nil {
		return record, err
	}
	if err := manager.Delete(ctx, record.TicketID); err != nil {
		var status *ticket.HTTPError
		if !errors.As(err, &status) || (status.Status != 404 && status.Status != 410) {
			return record, err
		}
	}
	if deleteDevice {
		if h.OAuth == nil || record.OAuthTag != h.OAuth.Tag() || record.Device == nil || !record.Device.JoinedBySession {
			return record, errors.New("no OAuth device binding recorded; run host wait after target readiness before deleting its node")
		}
		if err := h.OAuth.DeleteDevice(ctx, record.Device.NodeID, record.Device.TailnetIP); err != nil {
			return record, err
		}
	}
	record.Closed = true
	return record, h.saveRecord(record)
}

func LoadControllerConfig(path string) (ControllerConfig, error) {
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return ControllerConfig{}, err
		}
		path = filepath.Join(dir, "ssh-launchpad", "host.json")
	}
	raw, err := tailscaleapi.ReadPrivateFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ControllerConfig{}, nil
	}
	var cfg ControllerConfig
	if err != nil {
		return cfg, err
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return ControllerConfig{}, errors.New("invalid controller host.json")
	}
	return cfg, nil
}

type ControllerConfig struct {
	PrivateHub      string                   `json:"privateHub"`
	PublicHub       string                   `json:"publicHub"`
	ExpectedTailnet string                   `json:"expectedTailnet"`
	PublicKeyFile   string                   `json:"publicKeyFile"`
	AuthKey         string                   `json:"authKey,omitempty"`
	Addresses       map[string]string        `json:"logEndpointAddresses,omitempty"`
	OAuth           tailscaleapi.OAuthConfig `json:"oauth,omitempty"`
}
