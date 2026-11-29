package launchpad

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

func probeUnixFirewall(ctx context.Context, port int, policy FirewallPolicy) (FirewallState, error) {
	if _, err := exec.LookPath("ufw"); err == nil {
		out, err := runCommand(ctx, 8*time.Second, "ufw", "status", "verbose")
		if err != nil {
			err = unixFirewallCommandError(out, err)
			return FirewallState{Provider: "ufw"}, fmt.Errorf("read UFW status: %w", err)
		}
		if policy == FirewallScopedAssist {
			return parseUFWInventoryWithPolicy(string(out), port, true)
		}
		return parseUFWInventory(string(out), port)
	}
	if _, err := exec.LookPath("firewall-cmd"); err == nil {
		var state FirewallState
		var err error
		if policy == FirewallScopedAssist {
			state, err = probeScopedFirewalld(ctx, port)
		} else {
			state, err = probeFirewalld(ctx, port)
		}
		return state, err
	}
	return FirewallState{}, fmt.Errorf("no supported firewall provider was detected")
}

var errUnixFirewallAccessDenied = errors.New("administrator access is required to read firewall evidence")

func unixFirewallCommandError(out []byte, err error) error {
	if err == nil {
		return nil
	}
	message := strings.TrimSpace(string(out))
	if errors.Is(err, os.ErrPermission) || message == "ERROR: You need to be root to run this script" || strings.HasPrefix(message, "Authorization failed.\n") {
		return fmt.Errorf("%w: %w", errUnixFirewallAccessDenied, err)
	}
	return err
}

var ufwBlockingDefault = regexp.MustCompile(`(?m)^Default: (deny|reject) \(incoming\),`)

var ufwRule = regexp.MustCompile(`^\s*(\d+)(?:(?:-|:)(\d+))?(?:/tcp)?(?:\s+\(v6\))?\s+ALLOW(?:\s+IN)?\s+(.+?)\s*$`)

func parseUFWInventory(out string, port int) (FirewallState, error) {
	return parseUFWInventoryWithPolicy(out, port, false)
}

func parseUFWInventoryWithPolicy(out string, port int, scoped bool) (FirewallState, error) {
	s := FirewallState{Provider: "ufw"}
	fail := func() (FirewallState, error) {
		return s, fmt.Errorf("UFW contains an unsupported rule or unreadable default policy; review application profiles, raw rules and incoming exposure before Apply")
	}
	status, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	switch strings.TrimSpace(status) {
	case "Status: inactive":
		return s, fmt.Errorf("UFW is installed but inactive; enable and review UFW before Apply")
	case "Status: active":
		s.Enabled = true
	default:
		return s, fmt.Errorf("UFW status is unreadable; expected an explicit active or inactive status")
	}
	if !scoped && !ufwBlockingDefault.MatchString(out) {
		return fail()
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(strings.SplitN(line, "#", 2)[0])
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "Status:") || strings.HasPrefix(line, "Logging:") || strings.HasPrefix(line, "Default:") || strings.HasPrefix(line, "New profiles:") || strings.HasPrefix(line, "To ") || strings.HasPrefix(line, "--") {
			continue
		}
		// Outgoing rules do not open inbound SSH. Reject/deny rules can interfere
		// with reachability: do not certify them as successful allows.
		if strings.Contains(line, "ALLOW OUT") || strings.Contains(line, "DENY OUT") || strings.Contains(line, "REJECT OUT") {
			continue
		}
		match := ufwRule.FindStringSubmatch(line)
		if len(match) != 4 {
			if scoped {
				s.Inventory = append(s.Inventory, FirewallRuleEvidence{Name: "unclassified UFW rule", DisplayName: line})
				continue
			}
			return fail()
		}
		if !portSpecIncludes(match[1], match[2], port) {
			continue
		}
		scope := strings.TrimSpace(match[3])
		if scoped && match[2] == "" && !strings.HasPrefix(strings.ToLower(scope), "anywhere") {
			s.ManagedScopes = append(s.ManagedScopes, scope)
		}
		s.Ports = []int{port}
		s.Scopes = append(s.Scopes, scope)
		if match[2] != "" {
			s.PortRangeRules = append(s.PortRangeRules, line)
		}
		if broadFirewallScope(scope) || strings.HasPrefix(strings.ToLower(scope), "anywhere") {
			s.BroadExposure = true
		}
	}
	s.Checked = true
	return s, nil
}

func probeScopedFirewalld(ctx context.Context, port int) (FirewallState, error) {
	state := FirewallState{Provider: "firewall-cmd"}
	query := func(args ...string) (string, error) {
		out, err := runCommand(ctx, 8*time.Second, "firewall-cmd", args...)
		return strings.TrimSpace(string(out)), unixFirewallCommandError(out, err)
	}
	defaultZone, err := query("--get-default-zone")
	if err != nil {
		return state, fmt.Errorf("read firewalld default zone: %w", err)
	}
	active, err := query("--get-active-zones")
	if err != nil {
		return state, fmt.Errorf("read firewalld active zones: %w", err)
	}
	if defaultZone == "" || !slices.Contains(strings.Split(active, "\n"), defaultZone) {
		return state, fmt.Errorf("firewalld default zone is not active")
	}
	runtime, runErr := query("--zone="+defaultZone, "--list-rich-rules")
	persisted, diskErr := query("--permanent", "--zone="+defaultZone, "--list-rich-rules")
	if runErr != nil {
		return state, fmt.Errorf("read runtime firewalld rich rules: %w", runErr)
	}
	if diskErr != nil {
		return state, fmt.Errorf("read permanent firewalld rich rules: %w", diskErr)
	}
	state.Checked, state.Enabled = true, true
	found := func(raw string) map[string]bool {
		result := map[string]bool{}
		for _, line := range strings.Split(raw, "\n") {
			match := supportedRichRule.FindStringSubmatch(strings.TrimSpace(line))
			if len(match) == 4 && parseExactTCPPort(match[3], port) {
				result[normalizeFirewallScope(match[2])] = true
			}
		}
		return result
	}
	rules, saved := found(runtime), found(persisted)
	for scope := range rules {
		if !saved[scope] {
			state.PartialScopes = append(state.PartialScopes, scope)
		} else {
			state.ManagedScopes = append(state.ManagedScopes, scope)
		}
	}
	for scope := range saved {
		if !rules[scope] {
			state.PartialScopes = append(state.PartialScopes, scope)
		}
	}
	slices.Sort(state.ManagedScopes)
	slices.Sort(state.PartialScopes)
	if len(state.ManagedScopes) != 0 {
		state.Ports = []int{port}
	}
	for _, line := range strings.Split(runtime, "\n") {
		if line != "" {
			state.Inventory = append(state.Inventory, FirewallRuleEvidence{Name: "firewalld rich rule", DisplayName: line})
		}
	}
	return state, nil
}

func parseExactTCPPort(spec string, target int) bool {
	start, _, exact, ok := parsePortSpec(spec)
	return ok && exact && start == target
}

var supportedRichRule = regexp.MustCompile(`^rule family="(ipv4|ipv6)" source address="([^"]+)" port port="([^"]+)" protocol="tcp" accept$`)

func parseRichRules(out string, port int) (FirewallState, error) {
	s := FirewallState{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		m := supportedRichRule.FindStringSubmatch(line)
		if len(m) != 4 {
			return s, fmt.Errorf("unsupported rich rule: %s", line)
		}
		start, end, exact, ok := parsePortSpec(m[3])
		if !ok {
			return s, fmt.Errorf("invalid rich rule port")
		}
		if port < start || port > end {
			continue
		}
		s.Ports = []int{port}
		s.Scopes = append(s.Scopes, m[2])
		s.BroadExposure = s.BroadExposure || broadFirewallScope(m[2])
		if !exact {
			s.PortRangeRules = append(s.PortRangeRules, line)
		}
	}
	return s, nil
}
