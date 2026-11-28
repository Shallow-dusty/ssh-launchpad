package telemetry

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
	"github.com/Shallow-dusty/ssh-launchpad/internal/relay"
)

func cleanText(text string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[REDACTED]")
		}
	}
	text = launchpad.RedactDiagnosticText(relay.ScrubCredentials(text))
	if len(text) > maxMessageBytes {
		length := maxMessageBytes - len("…")
		for length > 0 && !utf8.RuneStart(text[length]) {
			length--
		}
		text = text[:length] + "…"
	}
	return text
}

// SanitizeSummary is the summary used before encrypting a prejoin error.
func SanitizeSummary(text string, secrets ...string) string {
	return cleanText(text, secrets...)
}

type Artifact struct {
	Name string
	Data []byte
}

type outcome struct {
	ActionID       string `json:"actionId"`
	Status         string `json:"status"`
	RebootRequired bool   `json:"rebootRequired,omitempty"`
}

func (r *Recorder) Artifacts(report launchpad.Report) ([]Artifact, error) {
	events := r.Events()
	var ndjson, summary bytes.Buffer
	enc := json.NewEncoder(&ndjson)
	for _, event := range events {
		if err := enc.Encode(event); err != nil {
			return nil, err
		}
		fmt.Fprintf(&summary, "%s [%s] %s %s\n", event.Timestamp, event.Level, event.Step, event.Message)
	}
	// Do not forward journal paths, command argv, environment inventory or
	// arbitrary raw process output. Include only the diagnostic projection.
	results := make([]outcome, 0, len(report.Results))
	for _, result := range report.Results {
		results = append(results, outcome{safeLabel(result.ActionID), safeLabel(result.Status), result.RebootRequired})
	}
	diagnostic, err := json.MarshalIndent(struct {
		Stage      string    `json:"stage"`
		Success    bool      `json:"success"`
		ExitCode   int       `json:"exitCode"`
		ReasonCode string    `json:"reasonCode,omitempty"`
		Results    []outcome `json:"results"`
		Started    time.Time `json:"started"`
		Finished   time.Time `json:"finished"`
	}{safeLabel(string(report.Stage)), report.Success, report.ExitCode, safeLabel(string(report.ReasonCode)), results, report.Started, report.Finished}, "", "  ")
	if err != nil {
		return nil, err
	}
	return []Artifact{{"events.jsonl", ndjson.Bytes()}, {"setup.log", summary.Bytes()}, {"diagnostics.json", append(diagnostic, '\n')}}, nil
}

// ConnectionArtifacts are for the private controller handoff, not feedback ZIP.
func ConnectionArtifacts(info launchpad.ConnectionInfo) ([]Artifact, error) {
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return nil, err
	}
	return []Artifact{{"connection.txt", []byte(info.Text())}, {"connection.json", append(data, '\n')}}, nil
}

func (r *Recorder) Upload(ctx context.Context, client *Client, files []Artifact) error {
	var failures []error
	for _, artifact := range files {
		if _, err := client.PutArtifact(ctx, r.id, artifact.Name, artifact.Data); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", artifact.Name, err))
		}
	}
	return errors.Join(failures...)
}

func (r *Recorder) ExportDesktopFeedback(report launchpad.Report) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(home, "Desktop", "ssh-launchpad-"+r.id+"-feedback.zip")
	if err := r.ExportFeedback(path, report); err != nil {
		return "", err
	}
	return path, nil
}

func (r *Recorder) ExportFeedback(path string, report launchpad.Report) error {
	files, err := r.Artifacts(report)
	if err != nil {
		return err
	}
	// #nosec G304 -- path is explicitly chosen by the operator or comes from the per-user Desktop helper.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_ = f.Close()
			_ = os.Remove(path)
		}
	}()
	z := zip.NewWriter(f)
	for _, file := range files {
		entry, err := z.Create(file.Name)
		if err != nil {
			return err
		}
		if _, err := entry.Write(file.Data); err != nil {
			return err
		}
	}
	if err := z.Close(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	done = true
	return nil
}
