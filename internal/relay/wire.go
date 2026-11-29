package relay

import (
	"regexp"

	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

// Event is compatible with Remote-Onboarder's event JSON and leaves host
// identity optional. Unified clients omit Computer and User.
type Event struct {
	SessionID string `json:"sessionId"`
	Sequence  int64  `json:"sequence"`
	Timestamp string `json:"timestamp,omitempty"`
	Level     string `json:"level,omitempty"`
	Step      string `json:"step,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Message   string `json:"message,omitempty"`
	Computer  string `json:"computer,omitempty"`
	User      string `json:"user,omitempty"`
}

type StoredEvent struct {
	Event
	ReceivedAt string `json:"receivedAt"`
	RemoteIP   string `json:"remoteIp,omitempty"` // For reading historic logs.
}

type SessionInfo struct {
	SessionID   string `json:"sessionId"`
	Bytes       int64  `json:"bytes"`
	UpdatedAt   string `json:"updatedAt"`
	TicketState string `json:"ticketState,omitempty"`
}

type SessionStatus struct {
	SessionID    string           `json:"sessionId"`
	Revision     string           `json:"revision"`
	TicketState  string           `json:"ticketState,omitempty"`
	Latest       *StoredEvent     `json:"latest,omitempty"`
	Artifacts    []string         `json:"artifacts,omitempty"`
	PrejoinError *ticket.Envelope `json:"prejoinError,omitempty"`
}

type EventReceipt struct {
	OK       bool  `json:"ok"`
	Received int64 `json:"received"`
}

var secretPattern = regexp.MustCompile(`(?i)\b(?:tskey-[A-Za-z0-9_+/=-]+|(?:authorization|auth[_ -]?key|client[_ -]?secret|password|token|credential)\s*[:=]\s*["']?(?:bearer\s+)?[^\s,;"']+)`)
var privateKeyPattern = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)

func ScrubCredentials(text string) string {
	if privateKeyPattern.MatchString(text) {
		return "[REDACTED PRIVATE KEY]"
	}
	return secretPattern.ReplaceAllString(text, "[REDACTED]")
}

var artifactNames = map[string]bool{
	"setup.log": true, "events.jsonl": true, "diagnostics.json": true, "openssh-msi.log": true, "tailscale-msi.log": true,
	"connection.txt": true, "connection.json": true, "upload-status.json": true, "manifest.json": true,
}

type ArtifactReceipt struct {
	OK     bool   `json:"ok"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
	Name   string `json:"name"`
}

func AllowedArtifact(name string) bool { return artifactNames[name] }
