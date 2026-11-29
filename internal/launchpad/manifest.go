package launchpad

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

type SessionManifest struct {
	SchemaVersion         int            `json:"schemaVersion"`
	Digest                string         `json:"digest,omitempty"`
	SessionID             string         `json:"sessionId"`
	CreatedAt             time.Time      `json:"createdAt"`
	Platform              Platform       `json:"platform"`
	TargetUser            string         `json:"targetUser"`
	TargetSID             string         `json:"targetSid,omitempty"`
	Status                string         `json:"status"`
	AddedPublicKeyMarkers []string       `json:"addedPublicKeyMarkers,omitempty"`
	AuthorizedKeysPaths   []string       `json:"authorizedKeysPaths,omitempty"`
	ManagedFirewallRules  []string       `json:"managedFirewallRules,omitempty"`
	SSHDDropInPath        string         `json:"sshdDropInPath,omitempty"`
	SSHDPreexisting       bool           `json:"sshdPriorRunning"`
	SSHDStartPolicy       string         `json:"sshdPriorStartPolicy,omitempty"`
	TailscaleJoined       bool           `json:"tailscaleJoinedBySession"`
	TailscaleInstalled    bool           `json:"installedBySession"`
	Tailscale             TransportState `json:"tailnetState,omitempty"`
	PendingLogout         bool           `json:"pendingLogout,omitempty"`
	Steps                 []ManifestStep `json:"steps,omitempty"`
}

type ManifestStep struct {
	ID         string            `json:"id"`
	Operation  string            `json:"operation"`
	Parameters map[string]string `json:"parameters,omitempty"`
	Rollback   []string          `json:"rollback,omitempty"`
	Path       string            `json:"path,omitempty"`
	Before     string            `json:"before,omitempty"`
	After      string            `json:"after,omitempty"`
	Finished   bool              `json:"finished,omitempty"`
	Restored   bool              `json:"restored,omitempty"`
}

type sessionWrite struct {
	path string
	data *SessionManifest
}

func (e Executor) sessionDirectory() string {
	if e.ManifestDir != "" {
		return e.ManifestDir
	}
	if runtime.GOOS == "windows" {
		return filepath.Join(programDataDir(), "SSHLaunchpad", "manifests")
	}
	return "/var/lib/ssh-launchpad/manifests"
}

func (e Executor) beginSession(id string, plan Plan, started time.Time) (*sessionWrite, error) {
	if id == "" {
		return nil, nil // Existing Apply does not create any session state.
	}
	if plan.Session == nil {
		return nil, errors.New("session Apply requires a bound target and service preimage")
	}
	dir := e.sessionDirectory()
	if err := ensureManifestDirectory(dir, e.ManifestDir == ""); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, id+".json")
	current, err := readSessionManifest(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if current == nil {
		// One active session owns the local scope. This avoids rolling back a
		// prior session's firewall/config into a newer session's policy.
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if candidate, ok := strings.CutSuffix(entry.Name(), ".json"); !ok || !ValidSessionID(candidate) {
				continue
			}
			existing, err := readSessionManifest(filepath.Join(dir, entry.Name()))
			if err != nil || existing.Status != "revoked" || existing.PendingLogout {
				return nil, errors.New("end or recover the existing local assist session before starting another")
			}
		}
		current = &SessionManifest{
			SchemaVersion: SchemaVersion, SessionID: id, Platform: plan.Platform, CreatedAt: started,
			TargetUser: plan.Session.TargetUser, TargetSID: plan.Session.TargetSID,
			SSHDPreexisting: plan.Session.SSHDRunning, SSHDStartPolicy: plan.Session.SSHDStartPolicy,
			Status: "active",
		}
	} else if current.Platform != plan.Platform || current.TargetUser != plan.Session.TargetUser || current.TargetSID != plan.Session.TargetSID || current.Status == "revoked" {
		return nil, errors.New("session target changed or the session has already been revoked")
	}
	return &sessionWrite{path: path, data: current}, nil
}

func (s *sessionWrite) begin(action Action) (int, error) {
	if s == nil {
		return -1, nil
	}
	step := ManifestStep{ID: action.ID, Operation: action.Operation, Parameters: action.Params}
	switch action.Operation {
	case "configure_keys":
		step.Path = action.Params["authorizedKeysPath"]
		if !filepath.IsAbs(step.Path) || action.Params["publicKeyMarker"] != keyMarker(s.data.SessionID) {
			return -1, errors.New("session authorization requires a bound keys path and marker")
		}
		if !slices.Contains(s.data.AuthorizedKeysPaths, step.Path) {
			s.data.AuthorizedKeysPaths = append(s.data.AuthorizedKeysPaths, step.Path)
		}
		s.data.AddedPublicKeyMarkers = []string{keyMarker(s.data.SessionID)}
	case "configure_sshd":
		step.Path = action.Params["configPath"]
		if dropIn := action.Params["dropInPath"]; dropIn != "" {
			step.Path, s.data.SSHDDropInPath = dropIn, dropIn
		}
		var err error
		step.Before, err = fileState(step.Path)
		if err != nil {
			return -1, err
		}
		step.Rollback = action.RollbackCommand
	case "configure_firewall":
		name := action.Params["ruleName"]
		if !slices.Contains(s.data.ManagedFirewallRules, name) {
			s.data.ManagedFirewallRules = append(s.data.ManagedFirewallRules, name)
		}
		step.Rollback = action.RollbackCommand
	case "enable_sshd":
		step.Rollback = action.RollbackCommand
	case "install_tailscale", "authenticate_tailscale":
		// Set only after native verification. A failed or interrupted auth
		// does not authorize a blind logout of the current Tailnet.
	default:
		return -1, nil
	}
	s.data.Steps = append(s.data.Steps, step)
	return len(s.data.Steps) - 1, writeSessionManifest(s.path, s.data)
}

func (s *sessionWrite) finish(index int, transport TransportState) error {
	if s == nil || index < 0 {
		return nil
	}
	step := &s.data.Steps[index]
	if step.Operation == "configure_sshd" {
		post, err := fileState(step.Path)
		if err != nil {
			return err
		}
		step.After = post
	}
	if step.Operation == "authenticate_tailscale" && transport.Online && transport.NodeID != "" && transport.IP != "" {
		s.data.TailscaleJoined = true
		s.data.Tailscale = transport
	}
	if step.Operation == "install_tailscale" {
		s.data.TailscaleInstalled = true
	}
	step.Finished = true
	return writeSessionManifest(s.path, s.data)
}

func (s *sessionWrite) syncRollback(report Report, actions []Action) error {
	if s == nil {
		return nil
	}
	for _, result := range report.Results {
		if result.Status != "rolled-back" {
			continue
		}
		for i := len(s.data.Steps) - 1; i >= 0; i-- {
			step := &s.data.Steps[i]
			if step.Restored || step.ID != result.ActionID {
				continue
			}
			for _, act := range actions {
				// Match the unique backup-bearing command if there are prior
				// phases with the same action ID.
				if act.ID == step.ID && (step.Operation == "configure_keys" || slices.Equal(step.Rollback, act.RollbackCommand)) {
					step.Restored = true
					break
				}
			}
			break
		}
	}
	return writeSessionManifest(s.path, s.data)
}

func fileState(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("session config requires an absolute path")
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "absent", nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return "", errors.New("session config is not a bounded regular file")
	}
	return FileSHA256(path)
}

func manifestDigest(record SessionManifest) string {
	record.Digest = ""
	data, _ := json.Marshal(record)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func readSessionManifest(path string) (*SessionManifest, error) {
	file, err := openJournalRead(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		return nil, errors.New("session manifest is not a private regular file")
	}
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	var manifest SessionManifest
	if err != nil || len(data) > limit || json.Unmarshal(data, &manifest) != nil ||
		manifest.SchemaVersion != SchemaVersion || !ValidSessionID(manifest.SessionID) ||
		filepath.Base(path) != manifest.SessionID+".json" ||
		len(manifest.Steps) > 128 || manifest.Digest != manifestDigest(manifest) {
		return nil, errors.New("session manifest is invalid or its SHA-256 digest changed")
	}
	return &manifest, nil
}

func writeSessionManifest(path string, record *SessionManifest) error {
	record.Digest = manifestDigest(*record)
	file, err := os.CreateTemp(filepath.Dir(path), ".manifest-*.tmp")
	if err != nil {
		return err
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	err = json.NewEncoder(file).Encode(record)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (e Executor) readTransport(ctx context.Context, platform Platform) TransportState {
	if e.TransportCheck != nil {
		return e.TransportCheck(ctx, platform)
	}
	return probeTailscale(ctx)
}

func expectedTailnetMatches(expected string, t TransportState) bool {
	if expected == "" {
		return true
	}
	normalize := func(value string) string { return strings.ToLower(strings.TrimSuffix(value, ".")) }
	return t.Online && (normalize(t.Tailnet) == normalize(expected) || normalize(t.MagicDNSSuffix) == normalize(expected))
}

func keyMarker(session string) string { return "# ssh-launchpad:" + session }

func (s *sessionWrite) attach(report *Report) {
	if s != nil {
		report.SessionID = s.data.SessionID
		report.ManifestPath = s.path
	}
}

func (s *sessionWrite) before(name string) error {
	if s != nil && len(s.data.Steps) >= 128 {
		return fmt.Errorf("session exceeds the supported mutation history before %s", name)
	}
	return nil
}
