package hub

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

type Config struct {
	DataDir            string
	LegacyDir          string // Optional read-only compatibility view.
	TrustLoopbackProxy bool
	now                func() time.Time
	publicBurst        float64
	publicRate         float64
}

type Server struct {
	data, legacy  *os.Root
	trustProxy    bool
	now           func() time.Time
	publicLimiter limiter
	mu            sync.Mutex
	changed       chan struct{}
	tickets       map[string]*relayTicket
	bySession     map[string]string
	ticketBytes   int
	artifactSlots chan struct{}
}

func New(config Config) (*Server, error) {
	if err := os.MkdirAll(config.DataDir, 0o700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(config.DataDir)
	if err != nil {
		return nil, err
	}
	var legacy *os.Root
	if config.LegacyDir != "" {
		legacy, err = os.OpenRoot(config.LegacyDir)
		if err != nil {
			_ = root.Close()
			return nil, err
		}
	}
	if config.now == nil {
		config.now = time.Now
	}
	if config.publicBurst <= 0 {
		config.publicBurst = 5
	}
	if config.publicRate <= 0 {
		config.publicRate = 10.0 / 60
	}
	return &Server{
		data: root, legacy: legacy, now: config.now, trustProxy: config.TrustLoopbackProxy,
		tickets: make(map[string]*relayTicket), bySession: make(map[string]string), changed: make(chan struct{}),
		publicLimiter: limiter{byIP: make(map[netip.Addr]bucket), burst: config.publicBurst, perSec: config.publicRate},
		artifactSlots: make(chan struct{}, 2),
	}, nil
}

func (s *Server) Close() error {
	if s.legacy != nil {
		return errors.Join(s.data.Close(), s.legacy.Close())
	}
	return s.data.Close()
}

func (s *Server) Reap(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.mu.Lock()
			s.expireTicketsLocked(s.now())
			s.mu.Unlock()
			s.publicLimiter.expire(s.now())
		}
	}
}

func (s *Server) changedLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *Server) PrivateHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.dashboard)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "time": s.now().UTC()})
	})
	mux.HandleFunc("POST /events", s.handleEvents)
	mux.HandleFunc("GET /sessions", s.handleSessions)
	mux.HandleFunc("GET /sessions/{id}", s.handleSession)
	mux.HandleFunc("GET /api/v1/sessions", s.handleSessions)
	mux.HandleFunc("GET /api/v1/sessions/{id}", s.handleSession)
	mux.HandleFunc("GET /api/v1/sessions/{id}/wait", s.waitSession)
	mux.HandleFunc("GET /artifacts/{session}/{name}", s.handleArtifacts)
	mux.HandleFunc("PUT /artifacts/{session}/{name}", s.handleArtifacts)
	mux.HandleFunc("POST /api/v1/tickets", s.createTicket)
	mux.HandleFunc("DELETE /api/v1/tickets/{id}", s.deleteTicket)
	return withHeaders(mux)
}

func (s *Server) PublicHandler() http.Handler {
	// This is deliberately not the private mux, a path-stripping proxy, or
	// a catch-all. Do not let path normalization redirect a public request.
	return withHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(r.URL.Path, "/")
		if len(parts) != 4 || parts[0] != "" || parts[1] != "t" || !ticket.ValidID(parts[2]) ||
			(parts[3] != "redeem" && parts[3] != "prejoin-error") ||
			r.URL.EscapedPath() != r.URL.Path || r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !s.publicLimiter.allow(publicSource(r, s.trustProxy), s.now()) {
			w.Header().Set("Retry-After", "6")
			http.Error(w, "ticket request rate limited", http.StatusTooManyRequests)
			return
		}
		if parts[3] == "redeem" {
			s.redeemTicket(w, r, parts[2])
		} else {
			s.prejoinError(w, r, parts[2])
		}
	}))
}

//go:embed dashboard.html
var dashboardHTML string

func (s *Server) dashboard(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'")
	_, _ = io.WriteString(w, dashboardHTML)
}

func withHeaders(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		handler.ServeHTTP(w, r)
	})
}

func decodeRequest(w http.ResponseWriter, r *http.Request, maxBytes int64, result any) bool {
	body := http.MaxBytesReader(w, r.Body, maxBytes)
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "cannot read request", http.StatusBadRequest)
		}
		return false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(result) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid JSON request", http.StatusBadRequest)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
