package telemetry

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/hub"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
	"github.com/Shallow-dusty/ssh-launchpad/internal/relay"
)

func TestPrivateDialOverrideStillValidatesSNIAndCertificate(t *testing.T) {
	var expectedHost string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.TLS.ServerName != expectedHost || !strings.HasPrefix(r.Host, expectedHost+":") {
			t.Error("TLS hostname or Host header was replaced by the dial IP")
		}
		if r.Method != "POST" || r.URL.Path != "/events" {
			t.Error("unexpected telemetry route")
		}
		_ = json.NewEncoder(w).Encode(relay.EventReceipt{OK: true, Received: 1})
	}))
	defer server.Close()
	expectedHost = server.Certificate().DNSNames[0]
	if strings.HasPrefix(expectedHost, "*.") {
		expectedHost = "fixture" + expectedHost[1:]
	}
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	host, port, err := net.SplitHostPort(parsed.Host)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	key := strings.ToUpper(expectedHost) + "."
	valid, err := NewClient("https://"+net.JoinHostPort(expectedHost, port)+"/events", map[string]string{key: host}, roots)
	if err != nil {
		t.Fatal(err)
	}
	event := relay.Event{SessionID: "dial-fixture", Sequence: 1, Message: "started"}
	if err := valid.SendEvent(context.Background(), event); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		roots *x509.CertPool
	}{
		{expectedHost, x509.NewCertPool()},
		{"wrong.example.test", roots},
	} {
		client, err := NewClient("https://"+net.JoinHostPort(tc.name, port)+"/events", map[string]string{tc.name: host}, tc.roots)
		if err != nil {
			t.Fatal(err)
		}
		if err := client.SendEvent(context.Background(), event); err == nil {
			t.Fatal("dial override bypassed TLS trust or hostname validation")
		}
	}
	if _, err := NewClient("http://"+net.JoinHostPort(expectedHost, port)+"/events", nil, roots); err == nil {
		t.Fatal("telemetry allowed plaintext endpoint")
	}
}

type fakeRunner struct{}

func (fakeRunner) Run(context.Context, []string, io.Writer) error { return nil }

type senderFunc func(context.Context, relay.Event) error

func (f senderFunc) SendEvent(ctx context.Context, event relay.Event) error { return f(ctx, event) }

func TestEngineEventsQueueOfflineThenFlushAfterJoin(t *testing.T) {
	const id = "integration-fixture"
	secret := "tskey-auth-" + "outbox-fixture-only"
	oauth := "fixture-oauth-secret"
	spool := filepath.Join(t.TempDir(), "spool")
	recorder, err := OpenRecorder(spool, id, secret, oauth, "fixture-device")
	if err != nil {
		t.Fatal(err)
	}
	engine := launchpad.NewEngine(nil)
	engine.Executor.Runner = fakeRunner{}
	engine.Executor.MutationLock = func() (func(), error) { return func() {}, nil }
	recorder.Attach(engine)
	plan := launchpad.Plan{Platform: launchpad.PlatformLinux, Actions: []launchpad.Action{{
		ID: "fixture-action", Operation: "fixture", Summary: "fixture-device " + secret + " " + oauth,
		Command: []string{"never-executed"}, Mutating: true,
	}}}
	report, err := engine.Executor.Apply(context.Background(), launchpad.DefaultProfile(), plan, launchpad.ApplyOptions{Confirmed: true, JournalDir: t.TempDir()})
	if err != nil || !report.Success || recorder.RecordError() != nil || len(recorder.Events()) != 2 {
		t.Fatalf("engine events not attached: %v %v", err, recorder.RecordError())
	}
	unavailable := senderFunc(func(context.Context, relay.Event) error { return errors.New("offline test") })
	if err := recorder.Flush(context.Background(), unavailable); err == nil {
		t.Fatal("offline replay falsely succeeded")
	}
	path := filepath.Join(spool, id+".telemetry.json")
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), secret) || strings.Contains(string(data), oauth) || strings.Contains(string(data), "fixture-device") {
		t.Fatal("unredacted data reached telemetry spool")
	}
	reopened, err := OpenRecorder(spool, id, secret, oauth, "fixture-device")
	if err != nil {
		t.Fatal(err)
	}
	app, err := hub.New(hub.Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	server := httptest.NewTLSServer(app.PrivateHandler())
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	client, err := NewClient(server.URL+"/events", nil, roots)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := reopened.Flush(ctx, client); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Flush(ctx, client); err != nil {
		t.Fatal(err)
	}
	raw, err := client.SessionLogs(ctx, id)
	if err != nil || strings.Count(string(raw), "\n") != 2 {
		t.Fatalf("sync failed or duplicated: %v", err)
	}
	files, err := reopened.Artifacts(report)
	if err != nil {
		t.Fatal(err)
	}
	if err = reopened.Upload(ctx, client, files); err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		downloaded, err := client.GetArtifact(ctx, id, file.Name)
		if err != nil || sha256.Sum256(downloaded) != sha256.Sum256(file.Data) {
			t.Fatalf("full artifact was not preserved: %s %v", file.Name, err)
		}
	}
	feedback := filepath.Join(t.TempDir(), "feedback.zip")
	if err := reopened.ExportFeedback(feedback, report); err != nil {
		t.Fatal(err)
	}
	z, err := zip.OpenReader(feedback)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	if len(z.File) != 3 {
		t.Fatal("feedback includes unexpected entries")
	}
	for _, item := range z.File {
		f, err := item.Open()
		if err != nil {
			t.Fatal(err)
		}
		buf, err := io.ReadAll(f)
		_ = f.Close()
		if err != nil || strings.Contains(string(buf), secret) || strings.Contains(string(buf), oauth) ||
			strings.Contains(string(buf), "fixture-device") || strings.Contains(string(buf), report.JournalPath) {
			t.Fatalf("feedback %s contains sensitive data", item.Name)
		}
	}
}

func TestArtifactRequiresMatchingSHA256ReceiptAndNoRedirect(t *testing.T) {
	sink := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("telemetry followed a downgrade redirect")
	}))
	defer sink.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/events" {
			http.Redirect(w, r, sink.URL, http.StatusTemporaryRedirect)
			return
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(relay.ArtifactReceipt{OK: true, Bytes: len(data), Name: "setup.log", SHA256: fmt.Sprintf("%064x", 1)})
	}))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	client, err := NewClient(server.URL+"/events", nil, roots)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.PutArtifact(context.Background(), "fixture", "setup.log", []byte("artifact\n")); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("bad checksum accepted: %v", err)
	}
	if err := client.SendEvent(context.Background(), relay.Event{
		SessionID: "fixture", Sequence: 1, Message: time.Now().UTC().Format(time.RFC3339),
	}); err == nil {
		t.Fatal("redirect reported as successful event")
	}
}
