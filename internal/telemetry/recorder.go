package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
	"github.com/Shallow-dusty/ssh-launchpad/internal/relay"
	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

const (
	maxQueuedEvents = 2048
	maxQueueFile    = 24 << 20
	maxMessageBytes = 1536
)

type state struct {
	Acked    int64         `json:"acked"`
	Sequence int64         `json:"sequence"`
	Events   []relay.Event `json:"events"`
}

type EventSender interface {
	SendEvent(context.Context, relay.Event) error
}

type Recorder struct {
	mu       sync.Mutex
	flushMu  sync.Mutex
	id       string
	path     string
	secrets  []string
	data     state
	recorded error
}

// OpenRecorder uses a private, redacted on-disk spool when dir is supplied.
// A separate network worker can replay it without invoking the engine again.
func OpenRecorder(dir, sessionID string, secrets ...string) (*Recorder, error) {
	if !ticket.ValidSessionID(sessionID) {
		return nil, errors.New("invalid telemetry spool session ID")
	}
	r := &Recorder{id: sessionID, secrets: slices.Clone(secrets)}
	if dir == "" {
		return r, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return nil, errors.New("telemetry spool requires a private regular directory")
	}
	r.path = filepath.Join(dir, sessionID+".telemetry.json")
	info, err = os.Lstat(r.path)
	if os.IsNotExist(err) {
		return r, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxQueueFile ||
		(runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return nil, errors.New("invalid telemetry spool file")
	}
	// #nosec G304 -- filename is derived from the validated session ID under the private spool directory.
	f, err := os.Open(r.path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	openInfo, err := f.Stat()
	if err != nil || !os.SameFile(info, openInfo) {
		return nil, errors.New("telemetry spool changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxQueueFile+1))
	if err != nil || len(data) > maxQueueFile || json.Unmarshal(data, &r.data) != nil || !r.validState() {
		return nil, errors.New("invalid telemetry spool contents")
	}
	return r, nil
}

func (r *Recorder) validState() bool {
	if r.data.Acked < 0 || r.data.Sequence < r.data.Acked || len(r.data.Events) > maxQueuedEvents {
		return false
	}
	var previous int64
	for _, event := range r.data.Events {
		if event.SessionID != r.id || event.Sequence <= previous || event.Sequence > r.data.Sequence || len(event.Message) > maxMessageBytes ||
			event.Computer != "" || event.User != "" ||
			event.Message != cleanText(event.Message, r.secrets...) || event.Step != safeLabel(event.Step) || event.Kind != safeLabel(event.Kind) {
			return false
		}
		previous = event.Sequence
	}
	return true
}

func (r *Recorder) Attach(engine *launchpad.Engine) {
	prior := engine.Executor.Sink
	engine.Executor.Sink = func(event launchpad.Event) {
		_ = r.Record(event)
		if prior != nil {
			prior(event)
		}
	}
}

func (r *Recorder) Record(event launchpad.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.data.Events) >= maxQueuedEvents {
		if r.data.Events[0].Sequence > r.data.Acked {
			r.recorded = errors.New("telemetry spool is full of unacknowledged events")
			return r.recorded
		}
		r.data.Events = r.data.Events[1:]
	}
	r.data.Sequence++
	stage := safeLabel(string(event.Stage))
	if event.ActionID != "" {
		stage += "/" + safeLabel(event.ActionID)
	}
	message := cleanText(event.Message, r.secrets...)
	if message == "" {
		message = safeLabel(event.Kind)
	}
	level := "INFO"
	switch event.Kind {
	case "error":
		level = "ERROR"
	case "warning", "reboot_required":
		level = "WARN"
	}
	r.data.Events = append(r.data.Events, relay.Event{
		SessionID: r.id, Sequence: r.data.Sequence, Timestamp: event.Timestamp.UTC().Format(time.RFC3339Nano),
		Step: stage, Level: level, Kind: safeLabel(event.Kind), Message: message,
	})
	r.recorded = r.persistLocked()
	return r.recorded
}

func safeLabel(input string) string {
	if input == "" || len(input) > 128 || strings.ContainsFunc(input, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '/')
	}) || relay.ScrubCredentials(input) != input {
		return "unspecified"
	}
	return input
}

func (r *Recorder) persistLocked() error {
	if r.path == "" {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(r.path), ".telemetry-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(r.data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), r.path)
}

func (r *Recorder) Flush(ctx context.Context, sender EventSender) error {
	r.flushMu.Lock()
	defer r.flushMu.Unlock()
	for {
		r.mu.Lock()
		// No lock is held during network I/O. Record remains available while
		// a pending batch waits for Tailnet connectivity.
		events := slices.Clone(r.data.Events)
		acked := r.data.Acked
		r.mu.Unlock()
		sent := false
		for _, event := range events {
			if event.Sequence <= acked {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := sender.SendEvent(ctx, event); err != nil {
				return err
			}
			r.mu.Lock()
			r.data.Acked = event.Sequence
			err := r.persistLocked()
			r.mu.Unlock()
			if err != nil {
				return err
			}
			sent = true
		}
		if !sent {
			return nil
		}
	}
}

func (r *Recorder) ReplayUntilCancelled(ctx context.Context, sender EventSender, interval time.Duration) {
	tick := time.NewTicker(max(interval, time.Second))
	defer tick.Stop()
	for {
		_ = r.Flush(ctx, sender)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (r *Recorder) Events() []relay.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.data.Events)
}

func (r *Recorder) RecordError() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.recorded
}
