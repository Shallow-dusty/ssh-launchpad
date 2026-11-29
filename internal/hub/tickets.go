package hub

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

const (
	maxTickets       = 2048
	maxTicketStorage = 32 << 20
)

type relayTicket struct {
	sessionID string
	expires   time.Time
	payload   *ticket.Envelope
	prejoin   *ticket.Envelope
	tokenHash [sha256.Size]byte
	tokenSet  bool
	state     string
}

func (s *Server) createTicket(w http.ResponseWriter, r *http.Request) {
	var input ticket.CreateRequest
	if !decodeRequest(w, r, 2*ticket.MaxPayload, &input) {
		return
	}
	if !ticket.ValidID(input.ID) || !ticket.ValidSessionID(input.SessionID) ||
		input.TTLSeconds < int(ticket.MinTTL/time.Second) || input.TTLSeconds > int(ticket.MaxTTL/time.Second) ||
		!input.Valid(ticket.MaxPayload) {
		http.Error(w, "invalid ticket", http.StatusBadRequest)
		return
	}
	var tokenHash [sha256.Size]byte
	if input.PrejoinTokenHash != "" {
		data, err := hex.DecodeString(input.PrejoinTokenHash)
		if err != nil || len(data) != sha256.Size {
			http.Error(w, "invalid prejoin digest", http.StatusBadRequest)
			return
		}
		copy(tokenHash[:], data)
	}
	now := s.now()
	item := &relayTicket{
		sessionID: input.SessionID, expires: now.Add(time.Duration(input.TTLSeconds) * time.Second),
		payload: &input.Envelope, tokenSet: input.PrejoinTokenHash != "", tokenHash: tokenHash, state: "pending",
	}
	s.mu.Lock()
	s.expireTicketsLocked(now)
	_, duplicateID := s.tickets[input.ID]
	_, duplicateSession := s.bySession[input.SessionID]
	status := http.StatusCreated
	switch {
	case duplicateID || duplicateSession:
		status = http.StatusConflict
	case len(s.tickets) >= maxTickets || s.ticketBytes+len(input.Ciphertext) > maxTicketStorage:
		status = http.StatusInsufficientStorage
	default:
		s.tickets[input.ID], s.bySession[input.SessionID] = item, input.ID
		s.ticketBytes += len(input.Ciphertext)
		s.changedLocked()
	}
	s.mu.Unlock()
	if status != http.StatusCreated {
		http.Error(w, "cannot create ticket", status)
		return
	}
	writeJSON(w, status, ticket.CreateResponse{ID: input.ID, ExpiresAt: item.expires})
}

func (s *Server) redeemTicket(w http.ResponseWriter, r *http.Request, id string) {
	// Public redeem uses POST with no body. Link previews and prefetchers
	// cannot redeem on GET. Ciphertext is cleared before the lock is released.
	if r.ContentLength > 0 {
		http.Error(w, "redeem expects no body", http.StatusBadRequest)
		return
	}
	// Reverse proxies may send an empty POST with chunked framing rather
	// than Content-Length: 0. Check at most one byte before consuming.
	if r.Body != nil && r.Body != http.NoBody {
		var first [1]byte
		if _, err := io.ReadFull(r.Body, first[:]); !errors.Is(err, io.EOF) {
			http.Error(w, "redeem expects no body", http.StatusBadRequest)
			return
		}
	}
	payload, status := s.takeTicket(id, "redeemed")
	if status != http.StatusOK {
		http.Error(w, "ticket expired or unavailable", status)
		return
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) takeTicket(id, next string) (*ticket.Envelope, int) {
	if !ticket.ValidID(id) {
		return nil, http.StatusNotFound
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	item := s.tickets[id]
	if item == nil {
		return nil, http.StatusNotFound
	}
	if !now.Before(item.expires) {
		s.removeTicketLocked(id)
		s.changedLocked()
		return nil, http.StatusGone
	}
	if item.payload == nil {
		return nil, http.StatusGone
	}
	payload := item.payload
	item.payload = nil
	item.state = next
	s.ticketBytes -= len(payload.Ciphertext)
	s.changedLocked()
	return payload, http.StatusOK
}

func (s *Server) prejoinError(w http.ResponseWriter, r *http.Request, id string) {
	var input ticket.PrejoinRequest
	if !decodeRequest(w, r, 2*ticket.MaxPrejoinSummary, &input) {
		return
	}
	if !ticket.ValidPrejoinToken(input.PrejoinToken) || !input.Valid(ticket.MaxPrejoinSummary) {
		http.Error(w, "invalid prejoin error", http.StatusBadRequest)
		return
	}
	digest := sha256.Sum256([]byte(input.PrejoinToken))
	now := s.now()
	s.mu.Lock()
	item := s.tickets[id]
	status := http.StatusNoContent
	switch {
	case item == nil || !now.Before(item.expires) || item.state != "redeemed" || !item.tokenSet:
		status = http.StatusNotFound
	case subtle.ConstantTimeCompare(digest[:], item.tokenHash[:]) != 1:
		status = http.StatusForbidden
	case item.prejoin != nil:
		status = http.StatusConflict
	case s.ticketBytes+len(input.Ciphertext) > maxTicketStorage:
		status = http.StatusInsufficientStorage
	default:
		item.prejoin = &input.Envelope
		s.ticketBytes += len(input.Ciphertext)
		s.changedLocked()
	}
	s.mu.Unlock()
	if status != http.StatusNoContent {
		http.Error(w, "prejoin submission not accepted", status)
		return
	}
	w.WriteHeader(status)
}

func (s *Server) deleteTicket(w http.ResponseWriter, r *http.Request) {
	_, status := s.takeTicket(r.PathValue("id"), "revoked")
	if status != http.StatusOK {
		http.Error(w, "ticket expired or unavailable", status)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) removeTicketLocked(id string) {
	item := s.tickets[id]
	if item.payload != nil {
		s.ticketBytes -= len(item.payload.Ciphertext)
	}
	if item.prejoin != nil {
		s.ticketBytes -= len(item.prejoin.Ciphertext)
	}
	delete(s.bySession, item.sessionID)
	delete(s.tickets, id)
}

func (s *Server) expireTicketsLocked(now time.Time) {
	changed := false
	for id, item := range s.tickets {
		if !now.Before(item.expires) {
			s.removeTicketLocked(id)
			changed = true
		}
	}
	if changed {
		s.changedLocked()
	}
}
