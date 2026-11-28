package ticket

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

func sample(now time.Time) Payload {
	profile := launchpad.DefaultProfile()
	profile.Transport.AuthKey = "tskey-auth-" + "test-ticket"
	return Payload{Version: Version, SessionID: "example-session", CreatedAt: now, ExpiresAt: now.Add(DefaultTTL),
		Preset: "assist", Components: []string{"ssh-hardening", "telemetry"}, Profile: profile}
}

func TestCodeAndAuthenticatedTicket(t *testing.T) {
	code, err := NewCode()
	if err != nil {
		t.Fatal(err)
	}
	short, err := code.Short()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := ParseCode(strings.ToLower(short))
	if err != nil || restored != code {
		t.Fatal("short-code round trip failed")
	}
	uri, err := code.URI("https://assist.example.test:8443")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseCode(uri)
	if err != nil || parsed.seed != code.seed || parsed.ID != code.ID || parsed.HubURL() != "https://assist.example.test:8443" {
		t.Fatal("self-describing code failed")
	}
	for _, input := range []string{
		strings.Replace(uri, "/t/", "/x/", 1),
		strings.Replace(uri, "#", "?seed=", 1),
		strings.Replace(uri, "slp://", "slp://example@", 1),
		short + ".extra",
	} {
		if _, err := ParseCode(input); !errors.Is(err, ErrCode) || strings.Contains(err.Error(), input) {
			t.Fatal("invalid code accepted or echoed")
		}
	}
	now := time.Now().UTC()
	payload := sample(now)
	e, err := code.Encrypt(payload, now)
	if err != nil {
		t.Fatal(err)
	}
	p, err := parsed.Decrypt(e, now)
	if err != nil || p.SessionID != payload.SessionID || p.Profile.Transport.AuthKey != payload.Profile.Transport.AuthKey {
		t.Fatal("ticket round trip failed")
	}
	other, _ := NewCode()
	wrongSeed := code
	wrongSeed.seed = other.seed
	wrongID := code
	wrongID.ID = other.ID
	for _, key := range []Code{wrongSeed, wrongID} {
		if _, err := key.Decrypt(e, now); err == nil {
			t.Fatal("decryption accepted the wrong seed or AAD")
		}
	}
	if _, err := code.Decrypt(e, now.Add(DefaultTTL)); !errors.Is(err, ErrExpired) {
		t.Fatal("expired ticket was accepted")
	}
	if _, err := code.DecryptPrejoinSummary(e); err == nil {
		t.Fatal("cross-purpose ciphertext accepted")
	}
	e.Ciphertext[0] ^= 1
	if _, err := code.Decrypt(e, now); err == nil {
		t.Fatal("tampered ticket was accepted")
	}
}

func TestTicketProfileValidation(t *testing.T) {
	code, err := NewCode()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for _, modify := range []func(*Payload){
		func(p *Payload) { p.Profile.SSH.PublicKeys = []string{"ssh-ed25519 invalid"} },
		func(p *Payload) { p.Profile.SSH.PasswordAuthentication = true },
		func(p *Payload) { p.Components = []string{"gui"} },
		func(p *Payload) { p.Components = []string{"openssh", "openssh"} },
		func(p *Payload) { p.Telemetry.PrejoinUploadToken = "bad" },
		func(p *Payload) { p.ExpiresAt = p.CreatedAt.Add(60 * time.Second) },
	} {
		payload := sample(now)
		modify(&payload)
		if _, err := code.Encrypt(payload, now); err == nil {
			t.Fatal("invalid ticket configuration accepted")
		}
	}
}

func TestTicketClientNeverFollowsRedirect(t *testing.T) {
	code, err := NewCode()
	if err != nil {
		t.Fatal(err)
	}
	redirected := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("client followed a downgrade redirect")
		w.WriteHeader(http.StatusOK)
	}))
	defer redirected.Close()
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.RequestURI != "/t/"+code.ID+"/redeem" {
			t.Errorf("unexpected redeem request %s %s", r.Method, r.RequestURI)
		}
		http.Redirect(w, r, redirected.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()
	client, err := NewClient(origin.URL, origin.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.Redeem(context.Background(), code, time.Now())
	var status *HTTPError
	if !errors.As(err, &status) || status.Status != http.StatusTemporaryRedirect {
		t.Fatal("redirect refusal did not return the original HTTP status")
	}
	if _, err = NewClient(redirected.URL, nil); err == nil {
		t.Fatal("unencrypted Hub origin accepted")
	}
}
