package assist

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/hub"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
	"github.com/Shallow-dusty/ssh-launchpad/internal/tailscaleapi"
	"github.com/Shallow-dusty/ssh-launchpad/internal/telemetry"
	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
	"golang.org/x/crypto/ssh"
)

const controllerKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEB"
const unrelatedKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgIC"

type runnerFunc func(context.Context, []string, io.Writer) error

func (f runnerFunc) Run(ctx context.Context, args []string, out io.Writer) error {
	return f(ctx, args, out)
}

type stateProbe struct{ snapshot *launchpad.Snapshot }

func (p stateProbe) Check(context.Context, launchpad.Profile) (launchpad.Snapshot, error) {
	return *p.snapshot, nil
}

func TestUnifiedAssistSessionOAuthCreateJoinWaitVerifyRevokeClose(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	root := t.TempDir()
	app, err := hub.New(hub.Config{DataDir: filepath.Join(root, "hub")})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	private, public := httptest.NewTLSServer(app.PrivateHandler()), httptest.NewTLSServer(app.PublicHandler())
	defer private.Close()
	defer public.Close()
	roots := x509.NewCertPool()
	roots.AddCert(private.Certificate())
	secret := "tskey-auth-" + "synthetic-unified-workflow"
	var deletions atomic.Int64
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/v2/oauth/token":
			if err := r.ParseForm(); err != nil || r.Form.Get("client_secret") != "fixture-oauth-secret" || r.Form.Get("grant_type") != "client_credentials" {
				t.Error("wrong OAuth request")
			}
			_, _ = io.WriteString(w, `{"access_token":"fixture-oauth-token","token_type":"Bearer","expires_in":3600}`)
		case r.Method == "POST" && r.URL.Path == "/api/v2/tailnet/example.test/keys":
			var input struct {
				Capabilities struct {
					Devices struct {
						Create struct {
							Reusable, Ephemeral, Preauthorized bool
							Tags                               []string
						}
					}
				}
				ExpirySeconds int
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				t.Error(err)
			}
			create := input.Capabilities.Devices.Create
			if create.Reusable || !create.Ephemeral || !create.Preauthorized || !slices.Equal(create.Tags, []string{tailscaleapi.DefaultTag}) ||
				input.ExpirySeconds != 1800 || r.Header.Get("Authorization") != "Bearer fixture-oauth-token" {
				t.Error("incorrect scope of auth key")
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"key": secret})
		case r.Method == "GET" && r.URL.Path == "/api/v2/tailnet/example.test/devices":
			_, _ = io.WriteString(w, `{"devices":[{"id":"fixture-device-legacy-id","nodeId":"fixture-node-id","addresses":["100.64.0.42"],"tags":["tag:remote-assist"]},{"id":"not-ours","nodeId":"another-node","addresses":["100.64.0.43"],"tags":["tag:remote-assist"]}]}`)
		case r.Method == "DELETE" && r.URL.Path == "/api/v2/device/fixture-device-legacy-id":
			deletions.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected API %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer api.Close()
	oauth, err := tailscaleapi.NewOAuth(tailscaleapi.OAuthConfig{ClientID: "fixture-client", ClientSecret: "fixture-oauth-secret", Tailnet: "example.test"}, api.URL, api.Client())
	if err != nil {
		t.Fatal(err)
	}
	host := Controller{PrivateHub: private.URL, PublicHub: public.URL, StateDir: filepath.Join(root, "host-state"), Roots: roots, Keys: oauth, OAuth: oauth}
	profile := launchpad.DefaultProfile()
	profile.SSH.PublicKeys = []string{controllerKey}
	profile.Transport.ExpectedTailnet = "example.test"
	profile.Transport.Install = true
	created, err := host.Create(ctx, profile, nil, ticket.DefaultTTL)
	if err != nil || created.SessionID == "" || !strings.Contains(created.AccessCode, "#") {
		t.Fatalf("controller creation failed: %v", err)
	}
	access, err := ticket.ParseCode(created.AccessCode)
	if err != nil {
		t.Fatal(err)
	}
	hostPath, _ := statePath(host.StateDir, created.SessionID, "host")
	data, err := os.ReadFile(hostPath)
	if err != nil || strings.Contains(string(data), strings.Split(created.AccessCode, "#")[1]) || strings.Contains(string(data), secret) {
		t.Fatal("controller stored credential from access code")
	}

	keysPath, configPath := filepath.Join(root, "authorized_keys"), filepath.Join(root, "sshd_config")
	oldKeys := "# keep this line\n"
	initialConfig := "PasswordAuthentication yes\n"
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(keysPath, oldKeys)
	write(configPath, initialConfig)
	hostPublicKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(controllerKey))
	if err != nil {
		t.Fatal(err)
	}
	key := launchpad.HostKey{Algorithm: hostPublicKey.Type(), Fingerprint: ssh.FingerprintSHA256(hostPublicKey), PublicKey: controllerKey}
	snapshot := launchpad.Snapshot{
		Platform: launchpad.PlatformLinux, TargetUser: "示例用户", Hostname: "synthetic-host", IsAdministrator: true,
		SSHClient: launchpad.Capability{Installed: true}, SSHServer: launchpad.Capability{Installed: true},
		SSHService: launchpad.ServiceState{Installed: true, ConfigPath: configPath, Name: "ssh", StartPolicy: "disabled"},
		SSHPort:    22, SSHAuthenticationChecked: true, SSHConfigValid: true, SSHPasswordAuthentication: true,
		SSHPubkeyAuthentication: true, SSHAuthorizedKeysFile: keysPath, SSHAuthorizedKeysFileChecked: true, AuthorizedKeysChecked: true,
		Firewall: launchpad.FirewallState{Provider: "ufw", Checked: true, Enabled: true}, HostKeys: []launchpad.HostKey{key},
		Tailscale: launchpad.TransportState{Installed: true},
	}
	// The test runs no platform commands; the runner updates only mock
	// evidence and files in t.TempDir to model native side effects.
	var restore, logout int
	runner := runnerFunc(func(_ context.Context, args []string, _ io.Writer) error {
		text := strings.Join(args, " ")
		switch {
		case slices.Contains(args, "up"):
			if !strings.Contains(text, secret) {
				return errors.New("auth key did not reach fake Tailnet join")
			}
			snapshot.Tailscale = launchpad.TransportState{Installed: true, Online: true, State: "Running", IP: "100.64.0.42", NodeID: "fixture-node-id", Tailnet: "example.test"}
		case strings.Contains(text, "awk ") && strings.Contains(text, "sshd -t"):
			write(configPath, "PasswordAuthentication no\n")
			snapshot.SSHPasswordAuthentication = false
		case strings.Contains(text, "ssh_dir="):
			write(keysPath, oldKeys+controllerKey+" # ssh-launchpad:"+created.SessionID+"\n")
			snapshot.AuthorizedKeysMatch, snapshot.AuthorizedKeysCount = true, 1
		case strings.Contains(text, "ufw allow"):
			snapshot.Firewall.Ports = []int{22}
			snapshot.Firewall.Scopes = []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48"}
		case strings.HasPrefix(text, "systemctl enable"):
			snapshot.SSHService.Running, snapshot.SSHService.StartPolicy = true, "enabled"
		case strings.Contains(text, "systemctl disable"):
			snapshot.SSHService.Running = false
			restore++
		case strings.Contains(text, "ufw --force delete"):
			snapshot.Firewall.Ports, snapshot.Firewall.Scopes = nil, nil
			restore++
		case strings.Contains(text, "cp -p") && strings.Contains(text, configPath):
			write(configPath, initialConfig)
			restore++
		case slices.Contains(args, "logout"):
			probe, err := telemetry.NewClient(private.URL+"/events", nil, roots)
			if err != nil {
				return err
			}
			status, err := probe.Wait(ctx, created.SessionID, "", 0)
			if err != nil || status.Latest == nil || status.Latest.Kind != "revoked" {
				return errors.New("Hub did not receive revoke before logout")
			}
			logout++
			snapshot.Tailscale = launchpad.TransportState{Installed: true, State: "NeedsLogin"}
		default:
			t.Fatalf("attempted unreviewed mock execution: %v", args)
		}
		return nil
	})
	engine := launchpad.NewEngine(nil)
	engine.Probe = stateProbe{&snapshot}
	engine.Executor = launchpad.Executor{
		MutationLock: func() (func(), error) { return func() {}, nil },
		Runner:       runner, ManifestDir: filepath.Join(root, "protected", "manifests"),
		AdministratorCheck: func(context.Context, launchpad.Platform) bool { return true },
		TransportCheck:     func(context.Context, launchpad.Platform) launchpad.TransportState { return snapshot.Tailscale },
	}
	guest := Joiner{StateDir: filepath.Join(root, "guest-state"), Engine: engine, Roots: roots, PublicHTTP: public.Client()}
	prepared, err := guest.Prepare(ctx, created.AccessCode, "")
	if err != nil || prepared.Preview().SessionID != created.SessionID {
		t.Fatalf("target redemption failed: %v", err)
	}
	if _, err := guest.Prepare(ctx, created.AccessCode, ""); err == nil || access.ID != created.TicketID {
		t.Fatal("replay succeeded or ID changed")
	}
	plan, err := guest.Plan(ctx, prepared)
	if err != nil || plan.Plan == nil || len(plan.Plan.Blockers) != 0 {
		t.Fatalf("fixture plan blocked: %v %+v", err, plan.Plan)
	}
	report, err := guest.Run(ctx, prepared, launchpad.ApplyOptions{Confirmed: true, ExpectedPlanDigest: plan.Plan.Digest})
	if err != nil || !report.Success || report.SessionTransport == nil || report.ManifestPath == "" {
		t.Fatalf("join failed: %v %+v", err, report)
	}
	guestPath, _ := statePath(guest.StateDir, created.SessionID, "guest")
	for _, path := range []string{guestPath, report.ManifestPath, report.JournalPath} {
		raw, err := os.ReadFile(path)
		if err != nil || strings.Contains(string(raw), secret) || strings.Contains(string(raw), prepared.telemetry.PrejoinUploadToken) {
			t.Fatalf("a locally stored report exposed a credential: %v", err)
		}
	}
	status, err := host.Wait(ctx, created.SessionID, "", nil)
	if err != nil || status.State != "ready" || status.Connection == nil ||
		!strings.Contains(status.Connection.SSHConfig, `User "示例用户"`) || strings.Contains(status.Connection.SSHCommand, " -l ") ||
		status.Connection.HostKeys[0].Fingerprint != key.Fingerprint {
		t.Fatalf("host did not receive verified Unicode connection artifact: %+v %v", status, err)
	}
	identity := filepath.Join(root, "fixture-key")
	write(identity, "simulated identity file")
	if err := VerifySSH(ctx, *status.Connection, identity, runnerFunc(func(_ context.Context, argv []string, _ io.Writer) error {
		config, err := os.ReadFile(argv[2])
		if err != nil || !strings.Contains(string(config), "StrictHostKeyChecking yes") || !slices.Contains(argv, "exit 0") {
			return fmt.Errorf("SSH probe did not verify the pinned host")
		}
		known, err := os.ReadFile(filepath.Join(filepath.Dir(argv[2]), "known_hosts"))
		if err != nil || !strings.Contains(string(known), "100.64.0.42 "+controllerKey) {
			return fmt.Errorf("temporary known_hosts did not match connection")
		}
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(keysPath)
	if err != nil || !strings.Contains(string(raw), "# ssh-launchpad:"+created.SessionID) {
		t.Fatal("session key was not marked")
	}
	write(keysPath, string(raw)+unrelatedKey+" new user key\n")
	for range 2 {
		result, err := guest.Revoke(ctx, created.SessionID, launchpad.RevokeOptions{Confirmed: true, Logout: true})
		if err != nil || !result.Success || result.PendingLogout {
			t.Fatalf("revoke did not converge: %+v %v", result, err)
		}
	}
	newKeys, _ := os.ReadFile(keysPath)
	config, _ := os.ReadFile(configPath)
	if string(newKeys) != oldKeys+unrelatedKey+" new user key\n" || string(config) != initialConfig || snapshot.SSHService.Running ||
		len(snapshot.Firewall.Ports) != 0 || restore != 3 || logout != 1 {
		t.Fatalf("revoke changed unrelated keys or missed preimage: keys=%q config=%q restored=%d logout=%d", newKeys, config, restore, logout)
	}
	for range 2 {
		record, err := host.Close(ctx, created.SessionID, true)
		if err != nil || !record.Closed || deletions.Load() != 1 {
			t.Fatalf("controller close did not delete exactly the bound node: %d %v", deletions.Load(), err)
		}
	}
}
