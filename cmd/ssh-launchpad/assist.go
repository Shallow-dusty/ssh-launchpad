package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/assist"
	"github.com/Shallow-dusty/ssh-launchpad/internal/components"
	"github.com/Shallow-dusty/ssh-launchpad/internal/elevation"
	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
	"github.com/Shallow-dusty/ssh-launchpad/internal/tailscaleapi"
	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

type assistIO struct {
	in                                io.Reader
	out, errOut                       io.Writer
	json, interactive, nonInteractive bool
}

func (u assistIO) output(value any) {
	_ = json.NewEncoder(u.out).Encode(value)
}

func (u assistIO) fail(code int, err error) int {
	if u.json {
		u.output(map[string]any{"schemaVersion": launchpad.SchemaVersion, "success": false, "exitCode": code, "error": err.Error()})
	} else {
		fmt.Fprintln(u.errOut, err)
	}
	return code
}

func assistFlags(name string) *flag.FlagSet {
	f := flag.NewFlagSet(name, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	return f
}

func runAssist(ctx context.Context, args []string, u assistIO) int {
	if len(args) == 0 {
		return u.fail(launchpad.ExitInvalidProfile, errors.New("expected host, join, or revoke"))
	}
	switch args[0] {
	case "host":
		return runHost(ctx, args[1:], u)
	case "join":
		return runJoin(ctx, args[1:], u)
	case "revoke":
		return runRevoke(ctx, args[1:], u)
	default:
		return u.fail(launchpad.ExitInvalidProfile, errors.New("unknown assist command"))
	}
}

func runHost(ctx context.Context, args []string, u assistIO) int {
	if len(args) == 0 {
		return u.fail(launchpad.ExitInvalidProfile, errors.New("expected host create, wait, verify, or close"))
	}
	op := args[0]
	flags := assistFlags("host " + op)
	configPath := flags.String("config", "", "private controller host.json")
	stateDir := flags.String("state-dir", "", "local controller state directory")
	if op == "create" {
		privateHub := flags.String("private-hub", "", "private HTTPS Hub origin")
		publicHub := flags.String("public-hub", "", "public HTTPS ticket origin")
		expected := flags.String("expected-tailnet", "", "expected Tailnet name or MagicDNS suffix")
		publicKey := flags.String("public-key-file", "", "controller OpenSSH public key")
		useFile := flags.String("auth-key-file", "", "file with single Tailscale auth key")
		useStdin := flags.Bool("auth-key-stdin", false, "read a Tailscale auth key from stdin")
		oauth := flags.Bool("ts-oauth", false, "issue a new one-time OAuth auth key")
		selection := flags.String("components", "", "comma-separated components from the embedded catalog")
		ttl := flags.Duration("ttl", ticket.DefaultTTL, "access code TTL")
		port := flags.Int("ssh-port", 22, "SSH port")
		if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 {
			return u.fail(launchpad.ExitInvalidProfile, errors.New("invalid host create arguments"))
		}
		cfg, err := assist.LoadControllerConfig(*configPath)
		if err != nil {
			return u.fail(launchpad.ExitInvalidProfile, err)
		}
		override(&cfg.PrivateHub, *privateHub)
		override(&cfg.PublicHub, *publicHub)
		override(&cfg.PublicKeyFile, *publicKey)
		override(&cfg.ExpectedTailnet, *expected)
		controller := assist.Controller{PrivateHub: cfg.PrivateHub, PublicHub: cfg.PublicHub, Addresses: cfg.Addresses, StateDir: *stateDir}
		modes := 0
		for _, enabled := range []bool{*useFile != "", *useStdin, *oauth} {
			if enabled {
				modes++
			}
		}
		if modes > 1 {
			return u.fail(launchpad.ExitInvalidProfile, errors.New("choose one auth-key source"))
		}
		switch {
		case *oauth:
			controller.OAuth, err = controllerOAuth(cfg.OAuth)
			controller.Keys = controller.OAuth
		case *useStdin:
			controller.Keys = tailscaleapi.Manual{Stdin: u.in}
		case *useFile != "" || cfg.AuthKey != "":
			controller.Keys = tailscaleapi.Manual{Path: *useFile, Key: cfg.AuthKey}
		}
		if err != nil {
			return u.fail(launchpad.ExitInvalidProfile, err)
		}
		key, err := readControllerPublicKey(cfg.PublicKeyFile)
		if err != nil {
			return u.fail(launchpad.ExitInvalidProfile, err)
		}
		profile := launchpad.DefaultProfile()
		profile.SSH.Port, profile.SSH.PublicKeys = *port, []string{key}
		profile.Transport.Install = true
		profile.Transport.ExpectedTailnet = cfg.ExpectedTailnet
		profile.Exposure.FirewallPolicy = launchpad.FirewallScopedAssist
		var ids []string
		if *selection != "" {
			for _, item := range strings.Split(*selection, ",") {
				ids = append(ids, strings.TrimSpace(item))
			}
			if err := components.ValidateSelection(ids); err != nil {
				return u.fail(launchpad.ExitInvalidProfile, err)
			}
		}
		result, err := controller.Create(ctx, profile, ids, *ttl)
		if err != nil {
			return u.fail(launchpad.ExitInvalidProfile, err)
		}
		if u.json {
			u.output(result)
		} else {
			fmt.Fprintf(u.out, "Session: %s\nAccess code: %s\nExpires: %s\nPrivate dashboard: %s\n",
				result.SessionID, result.AccessCode, result.ExpiresAt.Format(time.RFC3339), result.DashboardURL)
			for _, platform := range []string{"windows", "macos", "linux"} {
				fmt.Fprintf(u.out, "  %s: %s\n", platform, result.Commands[platform])
			}
		}
		return launchpad.ExitOK
	}
	if op != "wait" && op != "verify" && op != "close" {
		return u.fail(launchpad.ExitInvalidProfile, errors.New("unknown host subcommand"))
	}
	session := flags.String("session", "", "assist session ID")
	maxWait := flags.Duration("timeout", 35*time.Minute, "maximum time to wait")
	deleteDevice := flags.Bool("delete-tailscale-device", false, "delete only the verified OAuth-enrolled session node")
	identity := flags.String("identity-file", "", "controller private SSH key path")
	useCodeStdin := flags.Bool("code-stdin", false, "decrypt early error using the original access code from stdin")
	stream := flags.Bool("stream", false, "emit NDJSON progress instead of a single final JSON result")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || !ticket.ValidSessionID(*session) ||
		*maxWait <= 0 || *maxWait > 24*time.Hour {
		return u.fail(launchpad.ExitInvalidProfile, errors.New("invalid host command session or arguments"))
	}
	cfg, err := assist.LoadControllerConfig(*configPath)
	if err != nil {
		return u.fail(launchpad.ExitInvalidProfile, err)
	}
	controller := assist.Controller{StateDir: *stateDir, Addresses: cfg.Addresses}
	waitCtx, cancel := context.WithTimeout(ctx, *maxWait)
	defer cancel()
	if op == "close" {
		if *deleteDevice {
			controller.OAuth, err = controllerOAuth(cfg.OAuth)
			if err != nil {
				return u.fail(launchpad.ExitInvalidProfile, err)
			}
		}
		record, err := controller.Close(waitCtx, *session, *deleteDevice)
		if err != nil {
			return u.fail(launchpad.ExitPartialFailure, err)
		}
		u.output(map[string]any{"sessionId": record.SessionID, "closed": record.Closed})
		return launchpad.ExitOK
	}
	var rawCode string
	if *useCodeStdin {
		rawCode, err = readCode(u.in)
		if err != nil {
			return u.fail(launchpad.ExitInvalidProfile, err)
		}
	}
	status, err := controller.Wait(waitCtx, *session, rawCode, func(progress assist.HostStatus) {
		if *stream && u.json {
			u.output(progress)
		} else if !u.json {
			fmt.Fprintf(u.errOut, "%s: %s\n", progress.State, progress.Step)
		}
	})
	if err != nil {
		return u.fail(launchpad.ExitVerificationFailed, err)
	}
	if op == "verify" {
		if status.State != "ready" || status.Connection == nil {
			return u.fail(launchpad.ExitVerificationFailed, errors.New("target did not return ready connection information"))
		}
		if err := assist.VerifySSH(waitCtx, *status.Connection, *identity, nil); err != nil {
			return u.fail(launchpad.ExitVerificationFailed, err)
		}
		status.State = "verified"
	}
	if u.json {
		u.output(status)
	} else if status.Connection != nil {
		fmt.Fprint(u.out, status.Connection.Text())
	} else {
		fmt.Fprintf(u.out, "%s: %s\n", status.State, status.Message)
	}
	return launchpad.ExitOK
}

func override(dst *string, input string) {
	if input != "" {
		*dst = input
	}
}

func controllerOAuth(cfg tailscaleapi.OAuthConfig) (*tailscaleapi.OAuth, error) {
	override(&cfg.ClientID, os.Getenv("TAILSCALE_OAUTH_CLIENT_ID"))
	override(&cfg.ClientSecret, os.Getenv("TAILSCALE_OAUTH_CLIENT_SECRET"))
	override(&cfg.Tailnet, os.Getenv("TAILSCALE_TAILNET"))
	return tailscaleapi.NewOAuth(cfg, "", nil)
}

func readControllerPublicKey(path string) (string, error) {
	if path == "" {
		return "", errors.New("provide a controller public key with --public-key-file or host.json")
	}
	// #nosec G304 -- explicitly selected controller-side public key, read-only and bounded.
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("cannot open controller public key file")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 16*1024+1))
	key := strings.TrimSpace(string(data))
	if err != nil || len(data) > 16*1024 || launchpad.ValidatePublicKey(key) != nil {
		return "", errors.New("controller key file must contain one supported OpenSSH public key")
	}
	return key, nil
}

func readCode(in io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(in, 4097))
	if err != nil || len(data) > 4096 || len(strings.TrimSpace(string(data))) == 0 {
		return "", errors.New("cannot read access code from stdin")
	}
	return strings.TrimSpace(string(data)), nil
}

func runJoin(ctx context.Context, args []string, u assistIO) int {
	u.in = bufio.NewReader(u.in)
	return runJoinWith(ctx, args, u, func(state string, interactive bool) assist.Joiner {
		j := cliJoiner(state, interactive)
		j.ApplyOverride = func(ctx context.Context, engine *launchpad.Engine, p launchpad.Profile, opts launchpad.ApplyOptions) (launchpad.Report, error) {
			report, err := engine.ApplySession(ctx, p, opts)
			if report.ExitCode != launchpad.ExitNeedsElevation || !interactive || opts.NonInteractive {
				return report, err
			}
			return executeElevatedReport(ctx, p, opts, u.in, u.errOut, runtime.GOOS == "windows")
		}
		return j
	}, runtime.GOOS, launchpad.CurrentProcessElevated)
}

func runJoinWith(ctx context.Context, args []string, u assistIO, newJoiner func(string, bool) assist.Joiner, platform string, elevated func(context.Context) bool) int {
	f := assistFlags("join")
	var codeArg string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		codeArg, args = args[0], args[1:]
	}
	stdin := f.Bool("ticket-stdin", false, "read the access code without passing it in process arguments")
	hub := f.String("hub", "", "public HTTPS Hub origin for a short code")
	resume := f.Bool("resume", false, "resume the local session without redeeming its code")
	session := f.String("session", "", "session to resume")
	state := f.String("state-dir", "", "local session state directory")
	offline := f.String("offline-dir", "", "verified component cache")
	wait := f.Duration("wait-human", 0, "wait for OS approval")
	yes := f.Bool("yes", false, "confirm local changes for this assist session")
	digest := f.String("plan-digest", "", "digest of the reviewed session plan")
	dry := f.Bool("dry-run", false, "redeem once and preview without system changes")
	selfCut := f.Bool("allow-self-cut", false, "allow cutting an existing SSH path")
	external := f.String("external-verify-target", "", "independent recovery TCP endpoint")
	if err := f.Parse(args); err != nil || f.NArg() > 1 || (*yes && *dry) ||
		*wait < 0 || *wait > launchpad.MaxHumanWait {
		return u.fail(launchpad.ExitInvalidProfile, errors.New("invalid join arguments"))
	}
	if f.NArg() == 1 {
		if codeArg != "" {
			return u.fail(launchpad.ExitInvalidProfile, errors.New("expected one access code"))
		}
		codeArg = f.Arg(0)
	}
	if !*yes && !*dry && (!u.interactive || *stdin) {
		return u.fail(launchpad.ExitConfirmationRequired, errors.New("join requires explicit --yes or --dry-run before redeeming the one-time code"))
	}
	j := newJoiner(*state, u.interactive)
	var p assist.PreparedJoin
	var err error
	switch {
	case *resume && (*session == "" || codeArg != "" || *stdin):
		return u.fail(launchpad.ExitInvalidProfile, errors.New("join --resume needs a session ID and no access code"))
	case *resume:
		p, err = j.Resume(*session)
	case (*stdin && codeArg != "") || *session != "":
		return u.fail(launchpad.ExitInvalidProfile, errors.New("choose one access-code source or resume a session"))
	default:
		if codeArg == "" && !*stdin {
			return u.fail(launchpad.ExitInvalidProfile, errors.New("join needs an access code"))
		}
		if *dry && platform == "linux" && !elevated(ctx) {
			return u.fail(launchpad.ExitNeedsElevation, errors.New("a fresh Linux join --dry-run needs root access to inspect SSH and firewall policy; the access code was not redeemed. Re-run from an authorized root session, or preview an existing session with --resume"))
		}
		if *stdin {
			codeArg, err = readCode(u.in)
			if err != nil {
				return u.fail(launchpad.ExitInvalidProfile, err)
			}
		}
		p, err = j.Prepare(ctx, codeArg, *hub)
	}
	if err != nil {
		return u.fail(launchpad.ExitInvalidProfile, err)
	}
	p, err = p.WithSelection(nil, "", *offline)
	if err != nil {
		return u.fail(launchpad.ExitInvalidProfile, err)
	}
	if *dry {
		plan, err := j.Plan(ctx, p)
		if err != nil {
			return u.fail(launchpad.ExitVerificationFailed, err)
		}
		if plan.Plan != nil && len(plan.Plan.Blockers) > 0 {
			plan.Success, plan.ExitCode, plan.ReasonCode = false, launchpad.ExitVerificationFailed, launchpad.ReasonVerificationFailed
			plan.Error = "Join preview is blocked: " + strings.Join(plan.Plan.Blockers, " ")
		}
		u.output(plan)
		return plan.ExitCode
	}
	opts := launchpad.ApplyOptions{Confirmed: *yes, NonInteractive: u.nonInteractive, WaitHuman: *wait,
		AllowSelfCut: *selfCut, ExternalVerify: *external, AutoRollback: true, ExpectedPlanDigest: *digest}
	if !*yes {
		plan, err := j.Plan(ctx, p)
		if err != nil || plan.Plan == nil {
			return u.fail(launchpad.ExitVerificationFailed, errors.New("cannot review this assist plan"))
		}
		fmt.Fprintf(u.errOut, "Session %s · Tailnet %s · firewall %s\n", p.Preview().SessionID, p.Preview().ExpectedTailnet, p.Preview().FirewallPolicy)
		for _, action := range plan.Plan.Actions {
			fmt.Fprintln(u.errOut, " -", action.Summary)
		}
		if len(plan.Plan.Blockers) > 0 && !plan.Plan.RequiresPrivilegedReview {
			u.output(plan)
			return launchpad.ExitVerificationFailed
		}
		fmt.Fprint(u.errOut, "Apply these changes? [y/N] ")
		reader, ok := u.in.(*bufio.Reader)
		if !ok {
			reader = bufio.NewReader(u.in)
		}
		answer, _ := reader.ReadString('\n')
		if !strings.EqualFold(strings.TrimSpace(answer), "y") {
			return u.fail(launchpad.ExitConfirmationRequired, errors.New("installation declined"))
		}
		opts.Confirmed, opts.ExpectedPlanDigest = true, plan.Plan.Digest
	}
	report, err := j.Run(ctx, p, opts)
	if err != nil && !u.json {
		fmt.Fprintln(u.errOut, friendlyError(err))
	}
	u.output(report)
	return report.ExitCode
}

func runRevoke(ctx context.Context, args []string, u assistIO) int {
	f := assistFlags("revoke")
	id := f.String("session", "", "session to end")
	state := f.String("state-dir", "", "local session state directory")
	yes := f.Bool("yes", false, "confirm session removal")
	logout := f.Bool("logout-tailscale", true, "log out a Tailnet joined by this session")
	allow := f.Bool("allow-self-cut", false, "allow cutting the active SSH session")
	external := f.String("external-verify-target", "", "independent recovery endpoint")
	if err := f.Parse(args); err != nil || f.NArg() != 0 || !ticket.ValidSessionID(*id) {
		err := errors.New("revoke requires --session with a valid local session ID")
		if u.json {
			u.output(launchpad.Report{SchemaVersion: launchpad.SchemaVersion, Version: launchpad.Version, Stage: launchpad.StageRevoke,
				ExitCode: launchpad.ExitInvalidProfile, Error: err.Error()})
			return launchpad.ExitInvalidProfile
		}
		return u.fail(launchpad.ExitInvalidProfile, err)
	}
	j := cliJoiner(*state, u.interactive)
	report, err := j.Revoke(ctx, *id, launchpad.RevokeOptions{Confirmed: *yes, Logout: *logout, NonInteractive: u.nonInteractive,
		AllowSelfCut: *allow, FromSSH: launchpad.CurrentSessionIsSSH(), ExternalVerify: *external})
	if err != nil && !u.json {
		fmt.Fprintln(u.errOut, friendlyError(err))
	}
	u.output(report)
	return report.ExitCode
}

func cliJoiner(state string, interactive bool) assist.Joiner {
	return assist.Joiner{
		StateDir: state,
		RevokeOverride: func(ctx context.Context, id string, options launchpad.RevokeOptions) (launchpad.Report, error) {
			report, err := (launchpad.Executor{}).Revoke(ctx, id, options)
			if !shouldElevate(ctx, report, interactive, options.NonInteractive) {
				return report, err
			}
			elevated, elevateErr := executeProtocolRequest(ctx, "", runtime.GOOS == "windows", options.NonInteractive, func(response string) elevation.Request {
				return elevation.NewRevokeRequest(id, options, response, "")
			})
			if options.NonInteractive && elevated.ExitCode == launchpad.ExitNeedsElevation {
				return report, err
			}
			return elevated, elevateErr
		},
	}
}

func shouldElevate(ctx context.Context, report launchpad.Report, interactive, nonInteractive bool) bool {
	if !nonInteractive {
		return interactive && report.ExitCode == launchpad.ExitNeedsElevation
	}
	if report.HumanAction == nil || report.HumanAction.Code != launchpad.UnixSudoRequired {
		return false
	}
	probe, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	return sudoWithoutPrompt(probe)
}
