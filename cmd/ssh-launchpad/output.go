package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Shallow-dusty/ssh-launchpad/internal/launchpad"
)

func printSimpleCheck(report launchpad.Report) {
	writeSimpleCheck(os.Stdout, report)
}

func writeSimpleCheck(w io.Writer, report launchpad.Report) {
	if report.Snapshot == nil || !report.Success {
		fmt.Fprintf(w, "%s %s\n", glyph("[X]", "✗"), tr("checkFailed"))
		return
	}
	s := report.Snapshot
	fmt.Fprintln(w, tr("checkComplete"))
	auth := tr("unverified")
	if s.SSHAuthenticationChecked {
		auth = yesNo(s.SSHPubkeyAuthentication)
	}
	fmt.Fprintf(w, "  %s: %s\n  OpenSSH: %s\n  %s: %s\n  %s: %s\n  Tailscale: %s\n", tr("computer"), s.Hostname, yesNo(s.SSHServer.Installed), tr("serviceRunning"), yesNo(s.SSHService.Running), tr("pubkeyAuth"), auth, yesNo(s.Tailscale.Online))
	for _, issue := range append(append([]string{}, s.ProbeErrors...), s.Warnings...) {
		fmt.Fprintf(w, "! %s\n", humanDiagnostic(issue))
	}
	if s.SSHPolicyError != "" {
		fmt.Fprintf(w, "! %s\n", humanDiagnostic(s.SSHPolicyError))
	}
}

// Localize known diagnostics only at the presentation boundary. Reports,
// planner blockers and confirmation digests retain their exact evidence.
func humanDiagnostic(issue string) string {
	if path, ok := strings.CutPrefix(issue, "external AuthorizedKeysCommand in "); ok {
		if path, ok = strings.CutSuffix(path, " can grant access outside the managed key file; review with the host administrator before using this profile"); ok {
			return tr("externalKeys", path)
		}
	}
	if issue == "firewall: all three Windows Firewall profiles must be enabled with a blocking default inbound policy" {
		return tr("windowsFirewallProfiles")
	}
	return issue
}

func writePlainPlan(w io.Writer, plan *launchpad.Plan) {
	if plan == nil {
		return
	}
	if len(plan.Blockers) != 0 {
		title := "blockedPlan"
		if plan.RequiresPrivilegedReview {
			title = "reviewNeeded"
		}
		fmt.Fprintln(w, tr(title))
		for _, issue := range plan.Blockers {
			fmt.Fprintf(w, "! %s\n", humanDiagnostic(issue))
		}
	} else {
		fmt.Fprintln(w, tr("willChange"))
		for _, a := range plan.Actions {
			fmt.Fprintf(w, "  %s %s [%s] — %s\n", glyph("*", "•"), humanAction(a), a.Risk, a.Summary)
		}
	}
	for _, issue := range plan.Warnings {
		fmt.Fprintf(w, "! %s\n", humanDiagnostic(issue))
	}
	if plan.SelfCutDetected {
		fmt.Fprintln(w, tr("selfCutBlocked"))
	}
}

func printVerifyNextSteps(report launchpad.Report, profile launchpad.Profile) {
	if report.Success {
		fmt.Printf("\n%s %s\n", glyph("[OK]", "✓"), tr("ready"))
	} else {
		fmt.Printf("\n! %s\n", tr("verifyFailed"))
		if report.Error != "" {
			fmt.Println(report.Error)
		}
		return
	}
	host := "this-computer"
	if report.Snapshot != nil && report.Snapshot.Hostname != "" {
		host = report.Snapshot.Hostname
	}
	fmt.Printf("%s\n  ssh -p %d <username>@%s\n%s\n", tr("copyCommand"), profile.SSH.Port, host, tr("fingerprintWarning"))
}

func writeReport(path string, report launchpad.Report) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if path == "" || path == "-" {
		_, err = os.Stdout.Write(data)
		return err
	}
	parent := filepath.Dir(path)
	if parent != "." {
		// #nosec G301 G703 -- --output intentionally allows the caller to select a report directory.
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return err
		}
	}
	// #nosec G703 -- --output is an explicit caller-selected destination, not an archive member or server-controlled path.
	return os.WriteFile(path, data, 0o600)
}

type reportError struct {
	report launchpad.Report
	cause  error
}

func (e *reportError) Error() string { return e.report.Error }
func (e *reportError) Unwrap() error { return e.cause }

func friendlyError(err error) string {
	if err == nil {
		return tr("operationFailed")
	}
	var reported *reportError
	if errors.As(err, &reported) {
		switch reported.report.ReasonCode {
		case launchpad.ReasonDownloadFailed:
			return tr("checksumFailed")
		case launchpad.ReasonSelfCutBlocked:
			return tr("selfCutBlocked")
		case launchpad.ReasonElevationRequired:
			return tr("permissionPrompt")
		case launchpad.ReasonConfirmationRequired:
			return tr("confirmationRequired")
		case launchpad.ReasonPlanChanged:
			return tr("planChanged")
		case launchpad.ReasonMutationBusy:
			return tr("alreadyRunning")
		}
	}
	// Untyped file/runtime errors retain their actual detail, not a guessed
	// classification based on words such as network, checksum or private key.
	return err.Error()
}

func yesNo(value bool) string {
	if value {
		return tr("yes")
	}
	return tr("no")
}

func humanAction(action launchpad.Action) string {
	switch action.Operation {
	case "install_ssh":
		return tr("installSSH")
	case "configure_sshd":
		return tr("configureSSH")
	case "configure_keys":
		return tr("configureKeys")
	case "enable_sshd":
		return tr("enableSSH")
	case "configure_firewall":
		return tr("configureFirewall", action.Params["port"])
	case "enable_tailscaled":
		return tr("startTailscaled")
	case "authenticate_tailscale":
		return tr("signInTailscale")
	case "install_tailscale":
		return tr("installTailscale")
	default:
		return tr("systemChange")
	}
}

func localEvent(event launchpad.Event) string {
	switch event.Kind {
	case "started":
		return tr("working")
	case "completed":
		return tr("completed")
	case "rollback":
		return tr("rollingBack")
	default:
		return event.Message
	}
}

func printUsage(writer io.Writer) {
	fmt.Fprintln(writer, tr("usage"))
}
