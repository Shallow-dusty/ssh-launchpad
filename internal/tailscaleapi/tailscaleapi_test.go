package tailscaleapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestManualKeyTakesFileThenStdinThenConfig(t *testing.T) {
	ctx := context.Background()
	fixtureKey := "tskey-auth-" + "fixture-manual"
	if got, err := (Manual{Stdin: strings.NewReader(" \n" + fixtureKey + "\n"), Key: "unused"}).Issue(ctx, "fixture", time.Minute); err != nil || got != fixtureKey {
		t.Fatalf("stdin did not take priority: %v", err)
	}
	file := filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(file, []byte(fixtureKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if got, err := (Manual{Path: file, Key: "unused"}).Issue(ctx, "fixture", time.Minute); err != nil || got != fixtureKey {
			t.Fatalf("file did not take priority: %v", err)
		}
		if err := os.Chmod(file, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := (Manual{Path: file}).Issue(ctx, "fixture", time.Minute); err == nil {
			t.Fatal("world-readable auth key file accepted")
		}
	}
	if _, err := (Manual{Key: fixtureKey + "\n" + "unexpected"}).Issue(ctx, "fixture", time.Minute); err == nil || strings.Contains(err.Error(), fixtureKey) {
		t.Fatal("malformed key accepted or echoed")
	}
}

func TestOAuthOnlyDeletesStrictSessionMatchAndHidesErrorBodies(t *testing.T) {
	const secret = "fixture-oauth-secret"
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/oauth/token":
			_, _ = w.Write([]byte(`{"access_token":"fixture-token","token_type":"Bearer","expires_in":3600}`))
		case "/api/v2/tailnet/example.test/keys":
			w.WriteHeader(403)
			_, _ = w.Write([]byte(secret))
		case "/api/v2/tailnet/example.test/devices":
			_, _ = w.Write([]byte(`{"devices":[{"id":"other","nodeId":"fixture-node","addresses":["100.64.0.1"],"tags":["tag:unrelated"]}]}`))
		default:
			t.Error("attempted to delete an unrelated device")
			w.WriteHeader(500)
		}
	}))
	defer api.Close()
	c, err := NewOAuth(OAuthConfig{ClientID: "fixture", ClientSecret: secret, Tailnet: "example.test"}, api.URL, api.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Issue(context.Background(), "test-session", 30*time.Minute)
	var apiError *APIError
	if !errors.As(err, &apiError) || apiError.Status != 403 || strings.Contains(err.Error(), secret) {
		t.Fatal("error body escaped OAuth API")
	}
	if err := c.DeleteDevice(context.Background(), "fixture-node", "100.64.0.1"); err == nil {
		t.Fatal("cleanup accepted a different tag")
	}
}

func TestWindowsPrivateSDDLRejectsOtherTrustees(t *testing.T) {
	allowed := map[string]bool{"SY": true, "BA": true, "S-1-5-21-1-2-3-4": true}
	if !privateSDDL("D:P(A;;FA;;;SY)(A;ID;FA;;;BA)(A;;FA;;;S-1-5-21-1-2-3-4)", allowed) ||
		privateSDDL("D:P(A;;FA;;;WD)", allowed) || privateSDDL("D:NO_ACCESS_CONTROL", allowed) {
		t.Fatal("credential ACL classification is unsafe")
	}
}
