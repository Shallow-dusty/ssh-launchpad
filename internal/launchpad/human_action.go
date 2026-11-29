package launchpad

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type HumanActionCode string

const (
	WindowsUACRequired     HumanActionCode = "windows_uac_required"
	UnixSudoRequired       HumanActionCode = "unix_sudo_required"
	MacOSRemoteLoginTCC    HumanActionCode = "macos_remote_login_tcc"
	MacOSTailscaleApproval HumanActionCode = "macos_tailscale_vpn_approval"
)

type HumanAction struct {
	Code             HumanActionCode `json:"code"`
	Platform         Platform        `json:"platform"`
	Title            string          `json:"title"`
	Instruction      string          `json:"instruction"`
	AutoOpenedTarget string          `json:"autoOpenedTarget,omitempty"`
	PollCondition    string          `json:"pollCondition,omitempty"`
	ResumeCommand    string          `json:"resumeCommand"`
}

const macSharingSettings = "x-apple.systempreferences:com.apple.Sharing-Settings.extension"
const MaxHumanWait = 30 * time.Minute

var sessionIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func ValidSessionID(id string) bool { return sessionIdentifier.MatchString(id) }

func makeHumanAction(platform Platform, code HumanActionCode, session string) *HumanAction {
	action := &HumanAction{Code: code, Platform: platform, ResumeCommand: "ssh-launchpad plan"}
	if ValidSessionID(session) {
		action.ResumeCommand = "ssh-launchpad join --resume --session " + session
	}
	switch code {
	case WindowsUACRequired:
		action.Title = "Windows administrator approval required"
		action.Instruction = "Have the operator approve the reviewed Apply in an interactive terminal or SSH Launchpad Studio."
	case UnixSudoRequired:
		action.Title = "Administrator approval required"
		action.Instruction = "Have the operator review and confirm a fresh administrator plan. Use an interactive terminal for sudo approval or run both Plan and Apply from the same authorized root session."
	case MacOSRemoteLoginTCC:
		action.Title = "Enable Remote Login in macOS System Settings"
		action.Instruction = "Open System Settings → General → Sharing and turn on Remote Login. The managed key-only policy is retained while waiting."
		action.PollCondition = "tcp_listen_127.0.0.1:22"
	case MacOSTailscaleApproval:
		action.Title = "Approve Tailscale's VPN configuration"
		action.Instruction = "Choose Allow in the macOS VPN or network extension prompt for Tailscale."
		action.PollCondition = "tailscale_backend_running"
	}
	return action
}

func ApplyPermissionReport(report Report, session string) (Report, error) {
	platform := detectPlatform()
	if report.Plan != nil {
		platform = report.Plan.Platform
	}
	code := UnixSudoRequired
	if platform == PlatformWindows {
		code = WindowsUACRequired
	}
	return humanActionReport(report, makeHumanAction(platform, code, session))
}

func humanActionReport(report Report, action *HumanAction) (Report, error) {
	report.HumanAction = action
	report.ReasonCode = ReasonNeedsHumanAction
	return finishReportError(report, ExitNeedsHumanAction, errors.New(action.Instruction))
}

func (e Executor) observeHumanAction(ctx context.Context, runner CommandRunner, action Action, options ApplyOptions, output string) (bool, *HumanAction) {
	if ctx.Err() != nil {
		return false, nil
	}
	switch action.Operation {
	case "enable_sshd":
		ready := e.RemoteLoginReady
		if ready == nil {
			ready = localRemoteLoginReady
		}
		if ready(ctx) {
			return true, nil
		}
		human := makeHumanAction(PlatformMacOS, MacOSRemoteLoginTCC, options.SessionID)
		openCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := runner.Run(openCtx, macSharingCommand(), io.Discard); err == nil {
			human.AutoOpenedTarget = macSharingSettings
		}
		if e.waitForHuman(ctx, options.WaitHuman, ready) {
			return true, nil
		}
		return false, human
	case "authenticate_tailscale":
		if !macVPNApprovalPending(ctx, runner, output) {
			return false, nil
		}
		human := makeHumanAction(PlatformMacOS, MacOSTailscaleApproval, options.SessionID)
		if e.waitForHuman(ctx, options.WaitHuman, func(ctx context.Context) bool { return macTailscaleRunning(ctx, runner) }) {
			return true, nil
		}
		return false, human
	default:
		return false, nil
	}
}

func (e Executor) waitForHuman(ctx context.Context, limit time.Duration, ready func(context.Context) bool) bool {
	if limit <= 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, min(limit, MaxHumanWait))
	defer cancel()
	delay := e.Delay
	if delay == nil {
		delay = waitRiskDelay
	}
	for ctx.Err() == nil {
		if ready(ctx) {
			return true
		}
		if delay(ctx, 2*time.Second) != nil {
			return false
		}
	}
	return false
}

func localRemoteLoginReady(ctx context.Context) bool {
	dialer := net.Dialer{Timeout: 600 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "tcp", "127.0.0.1:22")
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func macSharingCommand() []string {
	command := []string{"/usr/bin/open", macSharingSettings}
	if uid, err := strconv.ParseUint(os.Getenv("SUDO_UID"), 10, 31); err == nil && uid != 0 {
		return append([]string{"/bin/launchctl", "asuser", strconv.FormatUint(uid, 10)}, command...)
	}
	return command
}

func macVPNApprovalPending(ctx context.Context, runner CommandRunner, output string) bool {
	output = strings.ToLower(output)
	if (strings.Contains(output, "vpn") || strings.Contains(output, "network extension")) &&
		(strings.Contains(output, "approval") || strings.Contains(output, "allow") || strings.Contains(output, "not approved")) {
		return true
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var state safeBuffer
	if err := runner.Run(probeCtx, []string{"/usr/bin/systemextensionsctl", "list"}, &state); err != nil {
		return false
	}
	for _, line := range strings.Split(strings.ToLower(state.String()), "\n") {
		if (strings.Contains(line, "tailscale") || strings.Contains(line, "w5364u7yzb")) &&
			(strings.Contains(line, "waiting for user") || strings.Contains(line, "awaiting user") || strings.Contains(line, "pending approval")) {
			return true
		}
	}
	return false
}

func macTailscaleRunning(ctx context.Context, runner CommandRunner) bool {
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var status safeBuffer
	if err := runner.Run(probeCtx, []string{tailscaleExecutable(PlatformMacOS), "status", "--json"}, &status); err != nil {
		return false
	}
	var result struct{ BackendState string }
	return json.Unmarshal([]byte(status.String()), &result) == nil && result.BackendState == "Running"
}
