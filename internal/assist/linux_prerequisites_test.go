package assist

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Shallow-dusty/ssh-launchpad/internal/components"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

func TestJoinReportsLinuxPrerequisiteBeforeApply(t *testing.T) {
	code, err := ticket.NewCode()
	if err != nil {
		t.Fatal(err)
	}
	token, err := ticket.NewPrejoinToken()
	if err != nil {
		t.Fatal(err)
	}
	var notices atomic.Int32
	hub := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/t/"+code.ID+"/prejoin-error" {
			t.Errorf("unexpected Hub route: %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var notice ticket.PrejoinRequest
		if err := json.NewDecoder(r.Body).Decode(&notice); err != nil || notice.PrejoinToken != token {
			t.Error("invalid prejoin upload")
			w.WriteHeader(400)
			return
		}
		text, err := code.DecryptPrejoinSummary(notice.Envelope)
		if err != nil || !strings.Contains(text, "trusted signed repository") || strings.Contains(text, token) {
			t.Errorf("unexpected prejoin guidance: %s (%v)", text, err)
		}
		notices.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hub.Close()
	p := launchpad.DefaultProfile()
	p.Download.Strategy = "package-manager"
	p.Transport.Install = true
	p.Components = []string{components.Tailscale, components.Telemetry}
	engine := launchpad.NewEngine(nil)
	engine.Probe = stateProbe{&launchpad.Snapshot{Platform: launchpad.PlatformLinux, PackageManager: "dnf", TargetUser: "fixture"}}
	dir := t.TempDir()
	joiner := Joiner{Engine: engine, StateDir: dir, PublicHTTP: hub.Client(), ApplyOverride: func(context.Context, *launchpad.Engine, launchpad.Profile, launchpad.ApplyOptions) (launchpad.Report, error) {
		t.Fatal("Join must not attempt Apply with unmet prerequisites")
		return launchpad.Report{}, nil
	}}
	report, err := joiner.Run(context.Background(), PreparedJoin{id: "linux-prereq-fixture", profile: p, code: code, publicHub: hub.URL, telemetry: ticket.Telemetry{PrejoinUploadToken: token}}, launchpad.ApplyOptions{Confirmed: true})
	if err == nil || report.Stage != launchpad.StageJoin || report.ExitCode != launchpad.ExitVerificationFailed || !strings.Contains(report.Error, "trusted signed repository") || notices.Load() != 1 {
		t.Fatalf("missing actionable local/Hub failure: %+v, %v (notices %d)", report, err, notices.Load())
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("blocked join created session state: %v (%v)", entries, err)
	}
}
