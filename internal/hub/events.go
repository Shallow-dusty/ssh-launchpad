package hub

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/relay"
	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

const (
	maxEventBytes   = 64 << 10
	maxSessionBytes = 16 << 20
	maxLogStorage   = 256 << 20
	maxSessions     = 1000
)

var errStorageFull = errors.New("private log storage limit reached")
var errSessionSequenceConflict = errors.New("event sequence conflicts with stored events")

type Event = relay.Event
type StoredEvent = relay.StoredEvent
type SessionInfo = relay.SessionInfo
type SessionStatus = relay.SessionStatus
type EventReceipt = relay.EventReceipt

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	var input Event
	if !decodeRequest(w, r, maxEventBytes, &input) {
		return
	}
	input.SessionID = strings.TrimSpace(input.SessionID)
	if !ticket.ValidSessionID(input.SessionID) || input.Sequence < 1 || strings.TrimSpace(input.Message) == "" {
		http.Error(w, "event requires a valid sessionId, positive sequence and message", http.StatusBadRequest)
		return
	}
	if len(input.Timestamp) > 64 || len(input.Level) > 32 || len(input.Step) > 512 || len(input.Kind) > 64 || len(input.Computer) > 512 || len(input.User) > 512 {
		http.Error(w, "event contains oversized fields", http.StatusBadRequest)
		return
	}
	for _, field := range []*string{&input.Timestamp, &input.Level, &input.Step, &input.Kind, &input.Message, &input.Computer, &input.User} {
		*field = relay.ScrubCredentials(*field)
	}
	err := s.appendEvent(input)
	switch {
	case errors.Is(err, errStorageFull):
		http.Error(w, "log storage limit reached", http.StatusInsufficientStorage)
	case errors.Is(err, errSessionSequenceConflict):
		http.Error(w, "event sequence conflicts with stored events", http.StatusConflict)
	case err != nil:
		http.Error(w, "store event failed", http.StatusInternalServerError)
	default:
		writeJSON(w, http.StatusOK, EventReceipt{OK: true, Received: input.Sequence})
	}
}

func (s *Server) appendEvent(event Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	logName := event.SessionID + ".jsonl"
	if info, err := s.data.Lstat(logName); err == nil && info.Mode().IsRegular() && info.Size() >= maxSessionBytes {
		return errStorageFull
	}
	last, err := lastEvent(s.data, logName)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if last != nil && event.Sequence <= last.Sequence {
		if event == last.Event {
			// When the acknowledgement was lost, replay the receipt without
			// appending the same event twice.
			return nil
		}
		return errSessionSequenceConflict
	}
	encoded, err := json.Marshal(StoredEvent{Event: event, ReceivedAt: s.now().UTC().Format(time.RFC3339Nano)})
	if err != nil {
		return err
	}
	entries, err := fs.ReadDir(s.data.FS(), ".")
	if err != nil {
		return err
	}
	var total, current int64
	var count int
	exists := false
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("non-regular session log")
		}
		total += info.Size()
		count++
		if entry.Name() == logName {
			exists, current = true, info.Size()
		}
	}
	add := int64(len(encoded) + 1)
	if total+add > maxLogStorage || current+add > maxSessionBytes || (!exists && count >= maxSessions) {
		return errStorageFull
	}
	file, err := s.data.OpenFile(logName, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := file.Write(append(encoded, '\n')); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	s.changedLocked()
	return nil
}

func openRegular(root *os.Root, name string) (*os.File, os.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("not regular storage")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, nil, err
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		file.Close()
		return nil, nil, errors.New("storage path changed")
	}
	return file, opened, nil
}

func lastEvent(root *os.Root, filename string) (*StoredEvent, error) {
	file, info, err := openRegular(root, filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data := make([]byte, min(info.Size(), 2*maxEventBytes))
	if len(data) == 0 {
		return nil, nil
	}
	if _, err := file.ReadAt(data, info.Size()-int64(len(data))); err != nil {
		return nil, err
	}
	data = bytes.TrimRight(data, "\n\r")
	if i := bytes.LastIndexByte(data, '\n'); i >= 0 {
		data = data[i+1:]
	}
	var value StoredEvent
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, errors.New("last session event is unreadable")
	}
	return &value, nil
}

func (s *Server) sources() []*os.Root {
	if s.legacy != nil {
		return []*os.Root{s.data, s.legacy}
	}
	return []*os.Root{s.data}
}

func (s *Server) handleSessions(w http.ResponseWriter, _ *http.Request) {
	sessions := map[string]SessionInfo{}
	for _, root := range s.sources() {
		entries, err := fs.ReadDir(root.FS(), ".")
		if err != nil {
			http.Error(w, "cannot list session logs", http.StatusInternalServerError)
			return
		}
		for _, entry := range entries {
			id, ok := strings.CutSuffix(entry.Name(), ".jsonl")
			_, seen := sessions[id]
			if !ok || seen || !ticket.ValidSessionID(id) || !entry.Type().IsRegular() {
				continue
			}
			if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
				sessions[id] = SessionInfo{SessionID: id, Bytes: info.Size(), UpdatedAt: info.ModTime().UTC().Format(time.RFC3339Nano)}
			}
		}
	}
	s.mu.Lock()
	s.expireTicketsLocked(s.now())
	for _, item := range s.tickets {
		info := sessions[item.sessionID]
		info.SessionID, info.TicketState = item.sessionID, item.state
		if info.UpdatedAt == "" {
			info.UpdatedAt = item.expires.UTC().Format(time.RFC3339Nano)
		}
		sessions[item.sessionID] = info
	}
	s.mu.Unlock()
	result := make([]SessionInfo, 0, len(sessions))
	for _, session := range sessions {
		result = append(result, session)
	}
	slices.SortFunc(result, func(a, b SessionInfo) int {
		if cmp := strings.Compare(b.UpdatedAt, a.UpdatedAt); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.SessionID, b.SessionID)
	})
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !ticket.ValidSessionID(id) {
		http.NotFound(w, r)
		return
	}
	name := id + ".jsonl"
	for _, root := range s.sources() {
		file, info, err := openRegular(root, name)
		if err != nil {
			continue
		}
		defer file.Close()
		w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
		http.ServeContent(w, r, name, info.ModTime(), io.NewSectionReader(file, 0, info.Size()))
		return
	}
	http.NotFound(w, r)
}

func (s *Server) sessionStatus(id string) (SessionStatus, <-chan struct{}) {
	s.mu.Lock()
	s.expireTicketsLocked(s.now())
	changed := s.changed
	result := SessionStatus{SessionID: id}
	if item := s.tickets[s.bySession[id]]; item != nil {
		result.TicketState, result.PrejoinError = item.state, item.prejoin
	}
	s.mu.Unlock()
	for _, root := range s.sources() {
		if latest, err := lastEvent(root, id+".jsonl"); err == nil && latest != nil {
			result.Latest = latest
			break
		}
	}
	result.Artifacts = s.sessionArtifacts(id)
	data, _ := json.Marshal(result)
	hash := sha256.Sum256(data)
	result.Revision = hex.EncodeToString(hash[:])
	return result, changed
}

func (s *Server) waitSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !ticket.ValidSessionID(id) {
		http.NotFound(w, r)
		return
	}
	after := r.URL.Query().Get("after")
	if after != "" {
		if data, err := hex.DecodeString(after); err != nil || len(data) != sha256.Size {
			http.Error(w, "invalid session revision", http.StatusBadRequest)
			return
		}
	}
	seconds := 20
	if raw := r.URL.Query().Get("timeout"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 || value > 20 {
			http.Error(w, "wait timeout must be between 0 and 20 seconds", http.StatusBadRequest)
			return
		}
		seconds = value
	}
	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	for {
		state, changed := s.sessionStatus(id)
		if after != state.Revision || seconds == 0 {
			writeJSON(w, http.StatusOK, state)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-timer.C:
			writeJSON(w, http.StatusOK, state)
			return
		case <-changed:
		}
	}
}

func storedDigest(body []byte) string {
	digest := sha256.Sum256(body)
	return fmt.Sprintf("%x", digest[:])
}
