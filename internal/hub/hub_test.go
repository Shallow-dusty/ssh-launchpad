package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

func testHub(t *testing.T, config Config) *Server {
	t.Helper()
	if config.DataDir == "" {
		config.DataDir = t.TempDir()
	}
	s, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func serve(h http.Handler, method, path string, payload any) *httptest.ResponseRecorder {
	var body *bytes.Reader
	switch p := payload.(type) {
	case nil:
		body = bytes.NewReader(nil)
	case string:
		body = bytes.NewReader([]byte(p))
	default:
		b, err := json.Marshal(payload)
		if err != nil {
			panic(err)
		}
		body = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, body)
	result := httptest.NewRecorder()
	h.ServeHTTP(result, req)
	return result
}

func newTicket(t *testing.T, s *Server, session string) (ticket.Code, ticket.Payload) {
	t.Helper()
	now := s.now()
	code, err := ticket.NewCode()
	if err != nil {
		t.Fatal(err)
	}
	token, err := ticket.NewPrejoinToken()
	if err != nil {
		t.Fatal(err)
	}
	payload := ticket.Payload{
		Version: ticket.Version, SessionID: session, CreatedAt: now, ExpiresAt: now.Add(ticket.DefaultTTL),
		Preset: "assist", Components: []string{"ssh-hardening"}, Profile: launchpad.DefaultProfile(),
		Telemetry: ticket.Telemetry{PrejoinUploadToken: token},
	}
	ciphertext, err := code.Encrypt(payload, now)
	if err != nil {
		t.Fatal(err)
	}
	response := serve(s.PrivateHandler(), "POST", "/api/v1/tickets", ticket.CreateRequest{
		ID: code.ID, SessionID: session, TTLSeconds: int(ticket.DefaultTTL.Seconds()),
		PrejoinTokenHash: ticket.TokenHash(token), Envelope: ciphertext,
	})
	if response.Code != http.StatusCreated || strings.Contains(response.Body.String(), token) {
		t.Fatalf("cannot mint synthetic ticket: HTTP %d", response.Code)
	}
	return code, payload
}

func TestPublicIsolationAndAtomicSingleConsumption(t *testing.T) {
	s := testHub(t, Config{publicBurst: 64})
	public := s.PublicHandler()
	code, payload := newTicket(t, s, "test-atomic")
	path := "/t/" + code.ID + "/redeem"
	for _, route := range []string{"/", "/healthz", "/sessions", "/events", "/artifacts/example/setup.log", "/api/v1/sessions/test-atomic/wait", "/api/v1/tickets", "/t/", path + "?extra=1", "/t//" + code.ID + "/redeem", path + "/"} {
		for _, method := range []string{"GET", "POST", "PUT", "DELETE"} {
			if result := serve(public, method, route, nil); result.Code != http.StatusNotFound || result.Header().Get("Location") != "" {
				t.Fatalf("public %s %s: unexpected HTTP %d", method, route, result.Code)
			}
		}
	}
	if result := serve(public, "GET", path, nil); result.Code != http.StatusMethodNotAllowed {
		t.Fatal("browser GET must not consume a ticket")
	}
	var group sync.WaitGroup
	const attempts = 32
	codes := make(chan int, attempts)
	for i := 0; i < attempts; i++ {
		group.Go(func() {
			reply := serve(public, "POST", path, nil)
			codes <- reply.Code
			if reply.Code != http.StatusOK {
				return
			}
			var box ticket.Envelope
			if reply.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(reply.Body.Bytes(), &box) != nil {
				t.Error("response is cacheable or missing ciphertext")
				return
			}
			if opened, err := code.Decrypt(box, s.now()); err != nil || opened.SessionID != payload.SessionID {
				t.Error("redeemed ticket cannot be decrypted")
			}
		})
	}
	group.Wait()
	close(codes)
	winners := 0
	for code := range codes {
		switch code {
		case http.StatusOK:
			winners++
		case http.StatusGone:
		default:
			t.Errorf("unexpected redeem HTTP %d", code)
		}
	}
	if winners != 1 || s.tickets[code.ID].payload != nil || s.ticketBytes != 0 {
		t.Fatalf("ticket was not atomically consumed before response, winners=%d", winners)
	}
	if result := serve(s.PrivateHandler(), "POST", path, nil); result.Code != http.StatusNotFound {
		t.Fatal("redeem route must live only on public listener")
	}
	entries, err := os.ReadDir(s.data.Name())
	if err != nil || len(entries) != 0 {
		t.Fatal("Hub wrote in-memory ticket data to disk")
	}
}

func TestRedeemAcceptsEmptyChunkedPOSTButNeverConsumesOnBody(t *testing.T) {
	s := testHub(t, Config{})
	code, _ := newTicket(t, s, "edge-framing-fixture")
	endpoint := "/t/" + code.ID + "/redeem"
	if reply := serve(s.PublicHandler(), http.MethodPost, endpoint, "not empty"); reply.Code != http.StatusBadRequest {
		t.Fatalf("fixed-length body returned HTTP %d", reply.Code)
	}
	for _, check := range []struct {
		body string
		want int
	}{
		{"not empty", http.StatusBadRequest},
		{"", http.StatusOK},
		{"", http.StatusGone},
	} {
		request := httptest.NewRequest(http.MethodPost, endpoint, io.NopCloser(strings.NewReader(check.body)))
		request.ContentLength = -1
		request.TransferEncoding = []string{"chunked"}
		reply := httptest.NewRecorder()
		s.PublicHandler().ServeHTTP(reply, request)
		if reply.Code != check.want {
			t.Fatalf("chunked request returned HTTP %d, want %d", reply.Code, check.want)
		}
	}
}

func TestTicketExpiryRevocationAndEncryptedPrejoin(t *testing.T) {
	now := time.Now().UTC()
	s := testHub(t, Config{now: func() time.Time { return now }, publicBurst: 64})
	public, private := s.PublicHandler(), s.PrivateHandler()
	code, payload := newTicket(t, s, "test-prejoin")
	prejoin := "/t/" + code.ID + "/prejoin-error"
	box, err := code.EncryptPrejoinSummary("synthetic prejoin summary")
	if err != nil {
		t.Fatal(err)
	}
	req := ticket.PrejoinRequest{PrejoinToken: payload.Telemetry.PrejoinUploadToken, Envelope: box}
	if got := serve(public, "POST", prejoin, req).Code; got != http.StatusNotFound {
		t.Fatalf("unredeemed ticket accepted prejoin upload: %d", got)
	}
	if got := serve(public, "POST", "/t/"+code.ID+"/redeem", nil).Code; got != http.StatusOK {
		t.Fatal(got)
	}
	forged := req
	forged.PrejoinToken, _ = ticket.NewPrejoinToken()
	if got := serve(public, "POST", prejoin, forged).Code; got != http.StatusForbidden {
		t.Fatal(got)
	}
	if got := serve(public, "POST", prejoin, req).Code; got != http.StatusNoContent {
		t.Fatal(got)
	}
	if got := serve(public, "POST", prejoin, req).Code; got != http.StatusConflict {
		t.Fatal(got)
	}
	result := serve(private, "GET", "/api/v1/sessions/test-prejoin/wait?timeout=0", nil)
	var progress SessionStatus
	if result.Code != http.StatusOK || strings.Contains(result.Body.String(), req.PrejoinToken) ||
		strings.Contains(result.Body.String(), "synthetic prejoin summary") ||
		json.Unmarshal(result.Body.Bytes(), &progress) != nil || progress.PrejoinError == nil {
		t.Fatal("prejoin state leaked or lost the ciphertext")
	}
	if summary, err := code.DecryptPrejoinSummary(*progress.PrejoinError); err != nil || summary != "synthetic prejoin summary" {
		t.Fatal("controller could not decrypt prejoin summary")
	}
	revoked, _ := newTicket(t, s, "test-revoke")
	if got := serve(private, "DELETE", "/api/v1/tickets/"+revoked.ID, nil).Code; got != http.StatusNoContent {
		t.Fatal(got)
	}
	if got := serve(public, "POST", "/t/"+revoked.ID+"/redeem", nil).Code; got != http.StatusGone {
		t.Fatal(got)
	}
	expired, _ := newTicket(t, s, "test-expired")
	now = now.Add(ticket.DefaultTTL)
	if got := serve(public, "POST", "/t/"+expired.ID+"/redeem", nil).Code; got != http.StatusGone {
		t.Fatal(got)
	}
	s.expireTicketsLocked(now)
	if len(s.tickets) != 0 || s.ticketBytes != 0 {
		t.Fatal("expiry did not release tickets and their ciphertext")
	}
}

func TestPublicRateLimitsTrustOnlyLoopbackProxy(t *testing.T) {
	now := time.Now()
	s := testHub(t, Config{now: func() time.Time { return now }, TrustLoopbackProxy: true})
	code, _ := ticket.NewCode()
	route := "/t/" + code.ID + "/redeem"
	send := func(remote, supplied string) int {
		r := httptest.NewRequest("POST", route, nil)
		r.RemoteAddr = remote
		r.Header.Set("X-SSHL-Client-IP", supplied)
		w := httptest.NewRecorder()
		s.PublicHandler().ServeHTTP(w, r)
		return w.Code
	}
	for i := range 5 {
		if got := send("192.0.2.10:1234", "198.51.100."+string(rune('0'+i))); got != http.StatusNotFound {
			t.Fatal(got)
		}
	}
	if got := send("192.0.2.10:1235", "198.51.100.9"); got != http.StatusTooManyRequests {
		t.Fatalf("untrusted forwarding header changed the bucket: %d", got)
	}
	if got := send("127.0.0.1:1235", "198.51.100.9"); got != http.StatusNotFound {
		t.Fatalf("trusted local proxy IP was not separated: %d", got)
	}
	now = now.Add(6 * time.Second)
	if got := send("192.0.2.10:1235", "198.51.100.9"); got != http.StatusNotFound {
		t.Fatalf("rate-limiter did not refill: %d", got)
	}
}

func TestPrivateEventsArtifactsCompatibilityAndWait(t *testing.T) {
	legacy := t.TempDir()
	if err := os.WriteFile(filepath.Join(legacy, "legacy.jsonl"), []byte("{\"sessionId\":\"legacy\",\"sequence\":1,\"message\":\"historical fixture\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := testHub(t, Config{LegacyDir: legacy})
	private := s.PrivateHandler()
	if get := serve(private, "GET", "/sessions/legacy", nil); get.Code != http.StatusOK || !strings.Contains(get.Body.String(), "historical fixture") {
		t.Fatalf("legacy logs unavailable: %d %s", get.Code, get.Body.String())
	}
	zero, _ := s.sessionStatus("synthetic")
	ready := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		ready <- serve(private, "GET", "/api/v1/sessions/synthetic/wait?timeout=5&after="+zero.Revision, nil)
	}()
	secret := "tskey-auth-" + "synthetic-fixture"
	event := Event{SessionID: "synthetic", Sequence: 1, Message: "started " + secret}
	for range 2 {
		if w := serve(private, "POST", "/events", event); w.Code != http.StatusOK {
			t.Fatal(w.Code)
		}
	}
	select {
	case response := <-ready:
		var state SessionStatus
		if json.Unmarshal(response.Body.Bytes(), &state) != nil || state.Latest == nil ||
			state.Revision == zero.Revision || strings.Contains(state.Latest.Message, secret) {
			t.Fatalf("wait missed new progress: %s", response.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("wait did not wake on event")
	}
	logs := serve(private, "GET", "/api/v1/sessions/synthetic", nil)
	if logs.Code != http.StatusOK || strings.Count(logs.Body.String(), "\n") != 1 {
		t.Fatalf("retry duplicated an accepted event: %q", logs.Body.String())
	}
	event.Message = "different retry"
	if got := serve(private, "POST", "/events", event).Code; got != http.StatusConflict {
		t.Fatal(got)
	}
	for _, name := range []string{"setup.log", "manifest.json", "connection.json"} {
		body := "fixture contents\n"
		path := "/artifacts/synthetic/" + name
		w := serve(private, "PUT", path, body)
		var ack ArtifactReceipt
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &ack) != nil ||
			ack.SHA256 != storedDigest([]byte(body)) || ack.Bytes != len(body) {
			t.Fatalf("unexpected upload receipt: %d %s", w.Code, w.Body.String())
		}
		got := serve(private, "GET", path, nil)
		if got.Code != http.StatusOK || got.Body.String() != body || got.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("artifact %q not preserved", name)
		}
	}
	if _, err := os.Stat(filepath.Join(legacy, "synthetic.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("legacy log directory received a write")
	}
}

func TestTLSClientsUseSeparatePrivateAndPublicRoutes(t *testing.T) {
	s := testHub(t, Config{})
	private, public := httptest.NewTLSServer(s.PrivateHandler()), httptest.NewTLSServer(s.PublicHandler())
	defer private.Close()
	defer public.Close()
	control, _ := ticket.NewClient(private.URL, private.Client())
	target, _ := ticket.NewClient(public.URL, public.Client())
	code, _ := ticket.NewCode()
	now := time.Now()
	payload := ticket.Payload{Version: ticket.Version, SessionID: "tls-fixture", CreatedAt: now, ExpiresAt: now.Add(time.Hour),
		Preset: "assist", Components: []string{"ssh-hardening"}, Profile: launchpad.DefaultProfile()}
	if _, err := control.Create(context.Background(), code, payload, now); err != nil {
		t.Fatal(err)
	}
	if got, err := target.Redeem(context.Background(), code, now); err != nil || got.SessionID != payload.SessionID {
		t.Fatal("TLS client failed to redeem")
	}
	var gone *ticket.HTTPError
	if _, err := target.Redeem(context.Background(), code, now); !errors.As(err, &gone) || gone.Status != http.StatusGone {
		t.Fatalf("TLS client did not see consumption: %v", err)
	}
}

func TestDashboardSafetyAndSymlinkRejection(t *testing.T) {
	for _, marker := range []string{`id="search"`, `id="pause"`, `id="follow"`, "textContent", "ticketStatus", "response.ok"} {
		if marker == "ticketStatus" {
			marker = "ticket-status"
		}
		if !strings.Contains(dashboardHTML, marker) {
			t.Fatalf("dashboard lost %s", marker)
		}
	}
	if strings.Contains(dashboardHTML, "innerHTML") {
		t.Fatal("untrusted session data must use safe DOM text")
	}
	s := testHub(t, Config{})
	outside := filepath.Join(t.TempDir(), "synthetic.txt")
	if err := os.WriteFile(outside, []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.data.Name(), "escape.jsonl")); err != nil {
		t.Skip("symlinks unavailable")
	}
	p := s.PrivateHandler()
	if w := serve(p, "GET", "/sessions/escape", nil); w.Code != http.StatusNotFound {
		t.Fatal("followed a linked session log")
	}
	if w := serve(p, "POST", "/events", Event{SessionID: "escape", Sequence: 1, Message: "must not escape"}); w.Code == http.StatusOK {
		t.Fatal("wrote to a linked session log")
	}
	if body, _ := os.ReadFile(outside); string(body) != "unchanged" {
		t.Fatal("outside file changed")
	}
}
