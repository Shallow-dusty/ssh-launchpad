package launchpad

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/Shallow-dusty/ssh-launchpad/internal/components"
)

type Planner struct{}

// tailscaleAuthCommandMarker stands in for the real tailscale-up argv in the
// reviewable plan. The auth key is materialized into the command only at Apply
// time so the secret never appears in the inspectable plan or the journal;
// the plan digest still binds it because the digest covers the whole profile.
const tailscaleAuthCommandMarker = "__ssh_launchpad_tailscale_auth__"

func (Planner) Build(profile Profile, snapshot Snapshot) (plan Plan) {
	plan = Plan{
		Timestamp:             time.Now().UTC(),
		ProfileName:           profile.Name,
		Platform:              snapshot.Platform,
		ReadOnly:              true,
		HighestRisk:           RiskLow,
		ReviewedWithElevation: snapshot.IsAdministrator,
	}
	probeBlockers := 0
	defer func() {
		// Never offer elevation as the remedy for a known hard blocker. A
		// permission-limited plan is still blocked and only permits a new review.
		plan.RequiresPrivilegedReview = !snapshot.IsAdministrator && probeBlockers > 0 && probeBlockers == len(plan.Blockers)
		for index := range plan.Actions {
			if profile.sessionID != "" && plan.Actions[index].Mutating {
				plan.Actions[index].RequiresElevation = true
			}
			if snapshot.SessionTransport == "ssh" && isSelfCutOperation(plan.Actions[index].Operation) {
				plan.Actions[index].SelfCutRisk = true
				if plan.Actions[index].Risk == RiskLow || plan.Actions[index].Risk == RiskMedium {
					plan.Actions[index].Risk = RiskHigh
				}
				plan.SelfCutDetected = true
			}
			if riskRank(plan.Actions[index].Risk) > riskRank(plan.HighestRisk) {
				plan.HighestRisk = plan.Actions[index].Risk
			}
		}
		plan.NoChanges = len(plan.Actions) == 0 && len(plan.Blockers) == 0
		plan.Digest = PlanDigest(profile, plan)
	}()
	if profile.sessionID != "" {
		plan.Session = &PlanSession{ID: profile.sessionID, TargetUser: snapshot.TargetUser, SSHDRunning: snapshot.SSHService.Running, SSHDStartPolicy: snapshot.SSHService.StartPolicy}
		if snapshot.windowsTarget != nil {
			plan.Session.TargetSID = snapshot.windowsTarget.SID
		}
		if snapshot.TargetUser == "" {
			plan.Blockers = append(plan.Blockers, "Identify the target user before starting a managed session.")
			return plan
		}
	}
	if profile.Target.Platform != PlatformAuto && profile.Target.Platform != snapshot.Platform {
		plan.Blockers = append(plan.Blockers, fmt.Sprintf("The profile targets %s, but this process detected %s. Apply is blocked on the wrong target platform.", profile.Target.Platform, snapshot.Platform))
		return plan
	}
	if profile.Target.WSL && snapshot.Platform != PlatformWSL {
		plan.Blockers = append(plan.Blockers, "The profile requires a WSL target, but this process is not running inside WSL.")
		return plan
	}
	if !profile.SSH.Enabled && profile.Components == nil {
		plan.Warnings = append(plan.Warnings, "SSH is disabled in the selected profile; no SSH mutations were planned.")
		return plan
	}
	configuresSSH := profile.configuresSSH()
	installsSSH := profile.SSH.Enabled && profile.HasComponent(components.OpenSSH)
	if (installsSSH || configuresSSH) && snapshot.Platform == PlatformWindows {
		if profile.Advanced.WindowsSSHService != "" && !strings.EqualFold(profile.Advanced.WindowsSSHService, "sshd") {
			plan.Blockers = append(plan.Blockers, "The Windows adapter only manages the SCM sshd service.")
		}
		if snapshot.SSHService.BindingError != "" {
			plan.Blockers = append(plan.Blockers, snapshot.SSHService.BindingError)
		}
		if snapshot.SSHService.ListenerConflict {
			plan.Blockers = append(plan.Blockers, "The requested SSH port has a TCP listener owned by a different process than the sshd service.")
		}
	}
	if configuresSSH && snapshot.Platform == PlatformMacOS {
		if profile.SSH.Port != 22 {
			plan.Blockers = append(plan.Blockers, "The macOS Remote Login adapter requires the stock launchd TCP port 22.")
		}
		if profile.SSH.PasswordAuthentication {
			plan.Blockers = append(plan.Blockers, "The managed macOS Remote Login policy requires key-only SSH.")
		}
	}
	if configuresSSH && snapshot.SSHPolicyError != "" {
		plan.Blockers = append(plan.Blockers, snapshot.SSHPolicyError)
		if snapshot.sshPolicyAccessDenied {
			probeBlockers++
		}
	}
	if configuresSSH && profile.firewallPolicy() != FirewallStrict && profile.SSH.PasswordAuthentication {
		plan.Blockers = append(plan.Blockers, "The selected firewall policy requires key-only SSH.")
	}
	if len(plan.Blockers) > 0 {
		return plan
	}
	if profile.Transport.Mode == "tailnet" && snapshot.Tailscale.Online && !expectedTailnetMatches(profile.Transport.ExpectedTailnet, snapshot.Tailscale) {
		plan.Blockers = append(plan.Blockers, "This device is already on a different Tailnet; SSH setup will not switch its existing membership.")
		return plan
	}
	tailscaleSelected := profile.HasComponent(components.Tailscale)
	if profile.Transport.Mode == "tailnet" && !snapshot.Tailscale.Online && (tailscaleSelected || configuresSSH) {
		transportReadyAfterApply := false
		installTransport := profile.Transport.Install && tailscaleSelected
		if !snapshot.Tailscale.Installed && installTransport {
			action := installTailscaleAction(profile, snapshot)
			if len(action.Command) == 0 {
				plan.Blockers = append(plan.Blockers, action.Reason)
			} else {
				plan.Actions = append(plan.Actions, action)
			}
		}
		if installTransport && snapshot.Tailscale.Installed && snapshot.tailscaledInactive {
			plan.Blockers = append(plan.Blockers, "The existing tailscaled service is stopped. Start it and run Check again to verify its current Tailnet before authorizing sign-in.")
			return plan
		}
		if (snapshot.Platform == PlatformLinux || snapshot.Platform == PlatformWSL) && installTransport && len(plan.Blockers) == 0 && !snapshot.Tailscale.Installed {
			if !snapshot.systemdBooted {
				plan.Blockers = append(plan.Blockers, "Automatic Tailscale setup needs a running systemd. Install and start tailscaled with the host's service manager, then run Check again.")
				return plan
			}
			a := baseAction("enable-tailscaled", "enable_tailscaled", "transport", RiskMedium, "Enable and start tailscaled", "The Tailscale daemon must be running before sign-in. Like the installed package, its startup setting is retained on rollback.")
			a.RequiresElevation = true
			a.Reversible = false
			a.Command = []string{"systemctl", "enable", "--now", "tailscaled.service"}
			plan.Actions = append(plan.Actions, a)
		}
		switch {
		case len(plan.Blockers) > 0:
			// The blocker above already explains why no transport action was planned.
		case tailscaleSelected && strings.TrimSpace(profile.Transport.AuthKey) != "" && (snapshot.Tailscale.Installed || installTransport):
			plan.Actions = append(plan.Actions, authenticateTailscaleAction(snapshot))
			plan.Warnings = append(plan.Warnings, "The profile carries a Tailscale auth key. It is used only during Apply and never appears in the plan, journal, or reports.")
			transportReadyAfterApply = true
		case !snapshot.Tailscale.Installed && installTransport:
			plan.Warnings = append(plan.Warnings, "This is a phased setup. After Tailscale is installed, sign in and run Check again; SSH and firewall changes are intentionally deferred.")
		case configuresSSH:
			plan.Blockers = append(plan.Blockers, "Tailnet exposure is selected, but Tailscale is not online. Install/sign in to Tailscale, then run Check again.")
		}
		if !transportReadyAfterApply && (configuresSSH || len(plan.Blockers) > 0) {
			return plan
		}
	}
	if (installsSSH || configuresSSH) && (!snapshot.SSHClient.Installed || !snapshot.SSHServer.Installed ||
		(snapshot.Platform == PlatformWindows && snapshot.SSHServer.BinaryExists != nil && !*snapshot.SSHServer.BinaryExists)) {
		if !installsSSH {
			plan.Blockers = append(plan.Blockers, "OpenSSH is missing or broken, but installation of the OpenSSH component is disabled.")
			return plan
		}
		action := installSSHAction(profile, snapshot)
		if snapshot.SSHServer.Installed && snapshot.SSHServer.BinaryExists != nil && !*snapshot.SSHServer.BinaryExists {
			action = repairSSHInstallAction(profile, snapshot)
		}
		if len(action.Command) == 0 {
			plan.Blockers = append(plan.Blockers, action.Reason)
			return plan
		}
		plan.Actions = append(plan.Actions, action)
		plan.Warnings = append(plan.Warnings, "Phased setup: restore OpenSSH first, then Check and review a new plan before authentication/firewall changes. The package manager may start its default service.")
		return plan
	}
	if !configuresSSH {
		plan.Warnings = append(plan.Warnings, "SSH hardening is not selected; SSH access, authorization and firewall were left unchanged.")
		return plan
	}
	if checksSELinuxPort(profile, snapshot.Platform) && snapshot.selinuxValidatedPort != profile.SSH.Port {
		reason := snapshot.selinuxPortError
		if reason == "" {
			reason = fmt.Sprintf("SELinux policy for TCP %d has not been checked; run Check before Apply.", profile.SSH.Port)
		}
		plan.Blockers = append(plan.Blockers, reason)
		return plan
	}
	if snapshot.SSHPolicyNotInitialized {
		plan.Warnings = append(plan.Warnings, "The target has no SSH policy file yet. Apply will use the inspected default template shipped with the registered sshd.")
	}
	if snapshot.Platform == PlatformWindows && profile.SSH.AdminAccessMode == AdminShared {
		plan.Warnings = append(plan.Warnings, "Shared administrator keys requested: a key in administrators_authorized_keys can authenticate as multiple Windows administrator accounts.")
	}
	configDrift := snapshot.SSHPort != profile.SSH.Port || snapshot.SSHPort == 0 || len(snapshot.SSHPorts) > 1 ||
		!snapshot.SSHConfigValid || !snapshot.SSHAuthenticationChecked || snapshot.SSHAdminScopeDrift ||
		snapshot.SSHPasswordAuthentication != profile.SSH.PasswordAuthentication ||
		snapshot.SSHKbdInteractiveAuthentication || !snapshot.SSHPubkeyAuthentication
	// An unprivileged macOS sshd -T often cannot read host keys. Do not
	// present an unobserved authentication policy as a configuration change.
	unknownMacPolicy := snapshot.Platform == PlatformMacOS && !snapshot.IsAdministrator && !snapshot.SSHAuthenticationChecked && snapshot.SSHPolicyError == ""
	if unknownMacPolicy {
		configDrift = false
		probeBlockers++
		plan.Blockers = append(plan.Blockers, "Effective macOS SSH authentication and key paths could not be inspected. Review a fresh administrator plan before changing SSH.")
	}
	if !profile.SSH.PasswordAuthentication && len(profile.SSH.PublicKeys) == 0 {
		switch {
		case unknownMacPolicy && !snapshot.AuthorizedKeysChecked:
			// The effective key path is part of the privileged review above.
		case !snapshot.AuthorizedKeysChecked:
			probeBlockers++
			plan.Blockers = append(plan.Blockers, "Password authentication is disabled, but the existing authorized_keys file could not be verified. Declare a controller public key or fix access before Apply.")
		case snapshot.AuthorizedKeysCount == 0:
			plan.Blockers = append(plan.Blockers, "Password authentication is disabled and no usable public key exists. Declare at least one controller public key before Apply.")
		}
	}
	keysDrift := len(profile.SSH.PublicKeys) > 0 && snapshot.AuthorizedKeysChecked && !snapshot.AuthorizedKeysMatch
	if len(profile.SSH.PublicKeys) > 0 && !snapshot.AuthorizedKeysChecked && !unknownMacPolicy {
		probeBlockers++
		plan.Blockers = append(plan.Blockers, "The target authorized_keys file could not be verified. Fix its permissions or run Check with sufficient access before applying.")
	}
	// Populate the new key path before reloading sshd with an authorization
	// scope change. Rollback in reverse restores the old scope first.
	if keysDrift && snapshot.SSHAdminScopeDrift {
		plan.Actions = append(plan.Actions, configureKeysAction(profile, snapshot))
	}
	if configDrift {
		plan.Actions = append(plan.Actions, configureSSHAction(profile, snapshot))
	}
	if keysDrift && !snapshot.SSHAdminScopeDrift {
		plan.Actions = append(plan.Actions, configureKeysAction(profile, snapshot))
	}
	beforeFirewall := len(plan.Blockers)
	planFirewall(&plan, profile, snapshot)
	if snapshot.firewallReadLimited && !snapshot.Firewall.Checked && supportedFirewallProvider(snapshot.Platform, snapshot.Firewall.Provider) {
		probeBlockers += len(plan.Blockers) - beforeFirewall
	}
	if !snapshot.SSHService.Running || snapshot.SSHService.StartPolicy == "disabled" {
		plan.Actions = append(plan.Actions, enableSSHAction(profile, snapshot))
	}
	return plan
}

// normalizeFirewallScope canonicalizes firewall scope strings so semantically
// equal scopes compare equal across providers. Windows normalizes CIDR
// notation into netmask form (100.64.0.0/10 -> 100.64.0.0/255.192.0.0),
// which Go's net.ParseCIDR rejects; convert netmask form back to CIDR before
// comparing, otherwise the planner would consider a correctly scoped rule
// drifted on every Check and rebuild it on every Apply.
func normalizeFirewallScope(scope string) string {
	part := strings.TrimSpace(scope)
	if part == "" {
		return ""
	}
	if _, network, err := net.ParseCIDR(part); err == nil {
		return strings.ToLower(network.String())
	}
	if ip, mask, ok := strings.Cut(part, "/"); ok {
		parsedIP := net.ParseIP(strings.TrimSpace(ip)).To4()
		parsedMask := net.ParseIP(strings.TrimSpace(mask)).To4()
		if parsedIP != nil && parsedMask != nil {
			if ones, bits := net.IPMask(parsedMask).Size(); bits == 32 {
				if _, network, err := net.ParseCIDR(fmt.Sprintf("%s/%d", parsedIP, ones)); err == nil {
					return strings.ToLower(network.String())
				}
			}
		}
	}
	return strings.ToLower(part)
}

func baseAction(id, operation, layer string, risk Risk, summary, reason string) Action {
	return Action{ID: id, Operation: operation, Layer: layer, Risk: risk, Summary: summary, Reason: reason, Mutating: true}
}

func firewallMatches(state FirewallState, profile Profile, snapshot Snapshot) bool {
	if !state.Checked || !state.Enabled || state.ManagedConflict || !supportedFirewallProvider(snapshot.Platform, state.Provider) || state.BroadExposure || len(state.UnresolvedBroadRules) > 0 || len(state.PortRangeRules) > 0 || len(state.StaleManagedRules) > 0 || !containsInt(state.Ports, profile.SSH.Port) {
		return false
	}
	desired := firewallScopeSet(exposureScopes(profile, snapshot))
	existing := firewallScopeSet(state.Scopes)
	if len(desired) == 0 || len(existing) != len(desired) {
		return false
	}
	for scope := range desired {
		if !existing[scope] {
			return false
		}
	}
	return true
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		result = append(result, value)
	}
	return result
}

func hasUnexpectedFirewallScopes(state FirewallState, desiredScopes []string, ignoreRemediableBroad bool) bool {
	desired := firewallScopeSet(desiredScopes)
	managed := firewallScopeSet(state.ManagedScopes)
	foreign := state.ForeignScopes
	if foreign == nil {
		foreign = state.Scopes
	} else {
		// ActiveStore records foreign rules separately even when they share
		// an address range with a rule owned by Launchpad.
		managed = nil
	}
	for scope := range firewallScopeSet(foreign) {
		if ignoreRemediableBroad && broadFirewallScope(scope) {
			continue
		}
		if managed[scope] {
			// Only the managed rule carries this scope, and Apply rewrites that
			// rule in place, so it is not unexplained inbound exposure.
			continue
		}
		if !desired[scope] {
			return true
		}
	}
	return false
}

// managedFirewallRuleName mirrors the Windows rule Apply owns and updates in
// place. The probe uses it to separate our own scope from foreign exposure.
func managedFirewallRuleName(port int) string {
	return fmt.Sprintf("SSH-Launchpad-TCP-%d", port)
}

func firewallScopeSet(scopes []string) map[string]bool {
	result := map[string]bool{}
	for _, raw := range scopes {
		parts := strings.FieldsFunc(raw, func(value rune) bool {
			return value == ',' || unicode.IsSpace(value)
		})
		for _, part := range parts {
			part = normalizeFirewallScope(part)
			if part == "" {
				continue
			}
			result[part] = true
		}
	}
	return result
}

func supportedFirewallProvider(platform Platform, provider string) bool {
	switch platform {
	case PlatformWindows:
		return provider == "windows-firewall"
	case PlatformLinux, PlatformWSL:
		return provider == "ufw" || provider == "firewall-cmd"
	case PlatformMacOS:
		return provider == "application-firewall"
	default:
		return false
	}
}

func exposureScopes(profile Profile, snapshot Snapshot) []string {
	switch profile.Exposure.Mode {
	case "tailnet":
		return []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48"}
	case "lan":
		if snapshot.Platform == PlatformWindows {
			return []string{"LocalSubnet"}
		}
		return append([]string(nil), snapshot.Network.LANScopes...)
	case "custom":
		valid := make([]string, 0, len(profile.Exposure.CustomCIDRs))
		for _, cidr := range profile.Exposure.CustomCIDRs {
			if _, _, err := net.ParseCIDR(cidr); err == nil {
				valid = append(valid, cidr)
			}
		}
		return valid
	default:
		return nil
	}
}

func psStringArray(values []string) string {
	if len(values) == 0 {
		return "@()"
	}
	quoted := make([]string, 0, len(values))
	for _, value := range values {
		quoted = append(quoted, "'"+strings.ReplaceAll(value, "'", "''")+"'")
	}
	return "@(" + strings.Join(quoted, ",") + ")"
}

func psCommand(script string) []string {
	return []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script}
}

func unixCommand(script string) []string {
	return []string{"/bin/sh", "-c", script}
}

func shQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func containsInt(values []int, value int) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}

func isSelfCutOperation(operation string) bool {
	switch operation {
	case "configure_sshd", "enable_sshd", "configure_firewall", "install_tailscale", "enable_tailscaled", "install_ssh", "repair_ssh_install", "authenticate_tailscale":
		return true
	default:
		return false
	}
}

func riskRank(r Risk) int {
	return map[Risk]int{RiskLow: 1, RiskMedium: 2, RiskHigh: 3, RiskCritical: 4}[r]
}

func stateDir(profile Profile) string {
	if profile.Advanced.StateDir != "" {
		return profile.Advanced.StateDir
	}
	if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		return "/var/lib/ssh-launchpad/journals"
	}
	return filepath.Join(".", "artifacts")
}
