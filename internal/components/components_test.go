package components

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestEmbeddedCatalogHasVerifiedPlatformAssets(t *testing.T) {
	catalog, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	for _, platform := range []string{"windows/amd64", "windows/arm64", "macos/amd64", "macos/arm64", "linux/amd64", "wsl/arm64"} {
		preset, err := catalog.AssistComponents(platform)
		if err != nil || len(preset) != 5 {
			t.Fatalf("wrong assist selection on %s: %v, %v", platform, preset, err)
		}
		openssh, ok := catalog.OfficialAsset(OpenSSH, platform)
		if ok != strings.HasPrefix(platform, "windows/") || (ok && openssh.Artifact.Publisher != MicrosoftPublisher) {
			t.Fatalf("unexpected OpenSSH platform asset: %s %+v", platform, openssh)
		}
		ts, ok := catalog.OfficialAsset(Tailscale, platform)
		if (strings.HasPrefix(platform, "windows/") || strings.HasPrefix(platform, "macos/")) != ok {
			t.Fatalf("wrong Tailscale asset for %s: %+v", platform, ts)
		}
	}
	if _, err := catalog.List("windows/386"); err == nil {
		t.Fatal("unsupported platform accepted")
	}
}

func TestCatalogSchemaFailsClosedOnSourceDigestPublisherAndDuplicates(t *testing.T) {
	for _, change := range [][2]string{
		{`"schemaVersion": 1`, `"schemaVersion": 7`},
		{`"assist": true`, `"extra": 0, "assist": true`},
		{"https://github.com/", "http://github.com/"},
		{"https://github.com/PowerShell/", "https://github.com/fixture/"},
		{"https://pkgs.tailscale.com/", "https://example.test/"},
		{"Microsoft Corporation", "Microsoft Corporation Similar Name"},
		{"Developer ID Installer: Tailscale Inc.", "unverified"},
		{"788d8643464a01eb63640a2fd746f9ed23d106b5a901a35f88dc8cd40e446ac9", "invalid-hash"},
		{`"id": "tailscale"`, `"id": "openssh"`},
	} {
		malformed := strings.Replace(string(defaultCatalog), change[0], change[1], 1)
		if _, err := Parse([]byte(malformed)); err == nil {
			t.Errorf("accepted malformed catalog change for %s", change[0])
		}
	}
	if err := ValidateSelection([]string{OpenSSH, OpenSSH}); err == nil {
		t.Fatal("duplicate component selection accepted")
	}
	if err := ValidateSelection([]string{GUI}); err == nil {
		t.Fatal("GUI should stay a separate distribution")
	}
}

func TestCacheThenOfflineAcquisitionDoesNotExecuteOrRefetch(t *testing.T) {
	payload := []byte("synthetic verified package data")
	var requests atomic.Int64
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write(payload)
	}))
	defer origin.Close()
	prior := http.DefaultTransport
	http.DefaultTransport = origin.Client().Transport
	defer func() { http.DefaultTransport = prior }()
	asset := Artifact{Name: "sample-package.msi", URL: origin.URL, Bytes: int64(len(payload)), SHA256: fmt.Sprintf("%x", sha256.Sum256(payload))}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "offline")
	first, err := Cache(ctx, asset, dir, nil)
	if err != nil || first.FromCache || requests.Load() != 1 {
		t.Fatalf("cache did not download exact artifact: %+v %v requests=%d", first, err, requests.Load())
	}
	reused, err := Cache(ctx, asset, dir, nil)
	if err != nil || !reused.FromCache || reused.Path != first.Path || requests.Load() != 1 {
		t.Fatalf("cache hit redownloaded: %+v %v", reused, err)
	}
	var progress int64
	staged, cleanup, err := Acquire(ctx, asset, dir, 0, func(received, total int64) {
		if total != asset.Bytes {
			t.Fatal("wrong progress total")
		}
		progress = received
	})
	if err != nil || !staged.FromCache || staged.Path == first.Path || requests.Load() != 1 || progress != asset.Bytes {
		t.Fatalf("failed offline staging: %+v %v", staged, err)
	}
	raw, err := os.ReadFile(staged.Path)
	cleanup()
	if err != nil || string(raw) != string(payload) {
		t.Fatal("staged bytes did not match")
	}
	if _, err := os.Stat(staged.Path); !os.IsNotExist(err) {
		t.Fatal("temporary installer copy persisted")
	}
	if err := os.WriteFile(first.Path, []byte(strings.Repeat("x", len(payload))), 0o600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		var err error
		if i == 0 {
			_, _, err = Acquire(ctx, asset, dir, 0, nil)
		} else {
			_, err = Cache(ctx, asset, dir, nil)
		}
		if err == nil || !strings.Contains(err.Error(), "SHA-256") || requests.Load() != 1 {
			t.Fatalf("corrupt cache accepted or hidden by network fallback: %v", err)
		}
	}
}

func TestMissingCacheFallsBackToPinnedHTTPS(t *testing.T) {
	body := []byte("official package fixture")
	var modified atomic.Bool
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if modified.Load() {
			_, _ = w.Write([]byte(strings.Repeat("x", len(body))))
		} else {
			_, _ = w.Write(body)
		}
	}))
	defer origin.Close()
	prior := http.DefaultTransport
	http.DefaultTransport = origin.Client().Transport
	defer func() { http.DefaultTransport = prior }()
	asset := Artifact{Name: "fixture.pkg", URL: origin.URL, Bytes: int64(len(body)), SHA256: fmt.Sprintf("%x", sha256.Sum256(body))}
	got, cleanup, err := Acquire(context.Background(), asset, t.TempDir(), 0, nil)
	if err != nil || got.FromCache {
		t.Fatalf("pinned download fallback failed: %+v %v", got, err)
	}
	defer cleanup()
	modified.Store(true) // Keep the same length and invalidate the checksum.
	if _, _, err := Acquire(context.Background(), asset, t.TempDir(), 0, nil); err == nil {
		t.Fatal("incorrect HTTPS payload matched the pin")
	}
}
