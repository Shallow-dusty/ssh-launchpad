package launchpad

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

func probeFirewall(ctx context.Context, platform Platform, port int, policy FirewallPolicy) (FirewallState, error) {
	if policy == FirewallNone {
		return FirewallState{}, nil
	}
	switch platform {
	case PlatformWindows:
		return probeWindowsFirewall(ctx, port, policy)
	case PlatformMacOS:
		return FirewallState{Checked: true, Enabled: true, Provider: "application-firewall"}, nil
	default:
		return probeUnixFirewall(ctx, port, policy)
	}
}

// Collect evidence from the same ActiveStore rule, application, service, port
// and address filters. Unknown TCP port keywords stay in the strict audit.
const windowsFirewallEvidenceScript = `$ErrorActionPreference='Stop'; [Console]::OutputEncoding=[Text.UTF8Encoding]::new($false); function Get-Evidence($rule,$filter){ $app=$rule | Get-NetFirewallApplicationFilter -ErrorAction Stop; $svc=$rule | Get-NetFirewallServiceFilter -ErrorAction Stop; $addr=$rule | Get-NetFirewallAddressFilter -ErrorAction Stop; if(@($app).Count -ne 1 -or @($svc).Count -ne 1 -or @($addr).Count -ne 1 -or @($filter).Count -ne 1){throw 'Incomplete Windows Firewall rule filters'}; [pscustomobject]@{name=$rule.Name;displayName=$rule.DisplayName;scope=($addr.RemoteAddress -join ',');exactPort=($filter.Protocol -in @('TCP','6') -and [string]$filter.LocalPort -eq [string]$target);program=[string]$app.Program;package=[string]$app.Package;service=[string]$svc.Service;protocol=[string]$filter.Protocol;localPort=($filter.LocalPort -join ',');policySource=[string]$rule.PolicyStoreSourceType}}; `

func windowsFirewallProbeScript(port int, broad bool) string {
	prelude := fmt.Sprintf("%s$target=%d; ", windowsFirewallEvidenceScript, port)
	selected := `$named=@(Get-NetFirewallRule -PolicyStore ActiveStore -Name 'OpenSSH-Server-In-TCP','sshd','SSH-Launchpad-TCP-*' -ErrorAction SilentlyContinue | Where-Object {$_.Enabled -eq 'True' -and $_.Direction -eq 'Inbound' -and $_.Action -eq 'Allow'}); `
	if broad {
		selected = `$named=@(Get-NetFirewallRule -PolicyStore ActiveStore -Name 'SSH-Launchpad-TCP-*' -ErrorAction SilentlyContinue | Where-Object {$_.Enabled -eq 'True' -and $_.Direction -eq 'Inbound' -and $_.Action -eq 'Allow'}); `
	}
	script := prelude + selected + `$rows=@(foreach($rule in $named){$f=$rule | Get-NetFirewallPortFilter -ErrorAction Stop; Get-Evidence $rule $f}); `
	if broad {
		script += `function Test-Port($spec){foreach($part in @($spec)-split ','){$part=$part.Trim(); if($part -match '^\d+$'){if([int]$part -eq $target){return $true}; continue}; if($part -match '^(\d+)-(\d+)$'){if($target -ge [int]$Matches[1] -and $target -le [int]$Matches[2]){return $true}; continue}; return $true}; return $false}; $rows+=@(Get-NetFirewallPortFilter -PolicyStore ActiveStore -ErrorAction Stop | Where-Object {$_.Protocol -in @('TCP','6','Any','256') -and (Test-Port $_.LocalPort)} | ForEach-Object {$f=$_; $rules=Get-NetFirewallRule -AssociatedNetFirewallPortFilter $f -ErrorAction Stop | Where-Object {$_.Name -notlike 'SSH-Launchpad-TCP-*' -and $_.Enabled -eq 'True' -and $_.Direction -eq 'Inbound' -and $_.Action -eq 'Allow'}; foreach($rule in $rules){Get-Evidence $rule $f}}); `
	}
	return script + `ConvertTo-Json -InputObject @($rows) -Compress`
}

func windowsFirewallInventoryScript(port int) string {
	return fmt.Sprintf("%s$target=%d; ", windowsFirewallEvidenceScript, port) +
		`$rules=@(Get-NetFirewallRule -PolicyStore ActiveStore -Direction Inbound -Enabled True -Action Allow -ErrorAction Stop); if($rules.Count -gt 1024){throw 'Firewall diagnostic inventory exceeds 1024 inbound allow rules'}; $rows=@(foreach($rule in $rules){$f=$rule | Get-NetFirewallPortFilter -ErrorAction Stop; Get-Evidence $rule $f}); ConvertTo-Json -InputObject @($rows) -Compress`
}

func readWindowsFirewallEvidence(ctx context.Context, timeout time.Duration, script string) ([]FirewallRuleEvidence, error) {
	out, err := runCommand(ctx, timeout, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	if err != nil {
		return nil, fmt.Errorf("read Windows Firewall rule evidence: %w", err)
	}
	var rules []FirewallRuleEvidence
	if err := json.Unmarshal(out, &rules); err != nil || rules == nil {
		return nil, fmt.Errorf("could not parse Windows Firewall rule evidence")
	}
	return rules, nil
}

func probeWindowsFirewall(ctx context.Context, port int, policy FirewallPolicy) (FirewallState, error) {
	scoped := policy == FirewallScopedAssist
	type inventory struct {
		rules []FirewallRuleEvidence
		err   error
	}
	var diagnostic chan inventory
	if scoped {
		// Full inventory is bounded and independent of the narrow ownership
		// check. Its failure is diagnostic, not a permission to touch rules.
		diagnostic = make(chan inventory, 1)
		go func() {
			rules, err := readWindowsFirewallEvidence(ctx, 20*time.Second, windowsFirewallInventoryScript(port))
			diagnostic <- inventory{rules, err}
		}()
	}
	rules, err := readWindowsFirewallEvidence(ctx, 45*time.Second, windowsFirewallProbeScript(port, !scoped))
	if err != nil {
		return FirewallState{Provider: "windows-firewall"}, err
	}
	state := classifyWindowsFirewall(rules, port)
	profiles := `$ErrorActionPreference='Stop'; $p=@(Get-NetFirewallProfile -PolicyStore ActiveStore -ErrorAction Stop); if($p.Count -ne 3 -or @($p | Where-Object {[string]$_.Enabled -ne 'True' -or [string]$_.DefaultInboundAction -ne 'Block'}).Count -ne 0){exit 1}`
	_, err = runCommand(ctx, 8*time.Second, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", profiles)
	state.Enabled = err == nil
	if scoped {
		inv := <-diagnostic
		state.Inventory = inv.rules
		if inv.err != nil {
			state.InventoryError = inv.err.Error()
		}
		return state, nil
	}
	if err != nil {
		return state, fmt.Errorf("all three Windows Firewall profiles must be enabled with a blocking default inbound policy")
	}
	return state, nil
}

func classifyWindowsFirewall(rules []FirewallRuleEvidence, port int) FirewallState {
	// A non-nil ForeignScopes separates outside exposure from stale scopes
	// belonging to exactly our own local, unfiltered TCP rule.
	state := FirewallState{Provider: "windows-firewall", Checked: true, ForeignScopes: []string{}}
	managed := 0
	for _, rule := range rules {
		ownedPort, namedManaged := managedFirewallRulePort(rule.Name)
		if namedManaged {
			if !strings.EqualFold(rule.PolicySource, "Local") || !windowsUnscoped(rule.Program) ||
				!windowsUnscoped(rule.Package) || !windowsUnscoped(rule.Service) ||
				(rule.Protocol != "TCP" && rule.Protocol != "6") || rule.LocalPort != strconv.Itoa(ownedPort) {
				state.ManagedConflict = true
				continue
			}
			if ownedPort != port {
				state.StaleManagedRules = append(state.StaleManagedRules, rule.Name)
				continue
			}
			managed++
			state.ManagedConflict = state.ManagedConflict || managed > 1
		} else if windowsRuleCannotReachSshd(rule.Program, rule.Package, rule.Service) {
			continue
		} else if !rule.ExactPort && !windowsRuleMayMatchPort(rule.LocalPort, port) {
			continue
		} else if rule.Protocol != "TCP" && rule.Protocol != "6" && rule.Protocol != "Any" && rule.Protocol != "256" {
			continue
		}
		state.Ports = []int{port}
		for _, scope := range strings.Split(rule.Scope, ",") {
			scope = normalizeFirewallScope(scope)
			state.Scopes = append(state.Scopes, scope)
			if namedManaged {
				state.ManagedScopes = append(state.ManagedScopes, scope)
			} else {
				state.ForeignScopes = append(state.ForeignScopes, scope)
			}
		}
		if namedManaged {
			// A broad prior scope in our exact managed rule can be narrowed.
			state.BroadExposure = state.BroadExposure || broadFirewallScope(rule.Scope)
			continue
		}
		name := rule.Name
		if name == "" {
			name = rule.DisplayName
		}
		if name == "" {
			name = "unnamed inbound rule"
		}
		if isThirdPartyBroadRule(rule.DisplayName, rule.Protocol, rule.LocalPort, rule.Scope, rule.Program, rule.Package, rule.Service) {
			state.ThirdPartyBroadRules = append(state.ThirdPartyBroadRules, name)
		}
		if !rule.ExactPort {
			state.PortRangeRules = append(state.PortRangeRules, name)
		}
		if broadFirewallScope(rule.Scope) {
			state.BroadExposure = true
			if isConventionalWindowsSSHRule(rule) {
				state.ConflictingRules = append(state.ConflictingRules, name)
			} else {
				state.UnresolvedBroadRules = append(state.UnresolvedBroadRules, name)
			}
		}
	}
	for _, values := range [][]string{state.Scopes, state.ManagedScopes, state.ForeignScopes, state.ConflictingRules, state.StaleManagedRules, state.UnresolvedBroadRules, state.PortRangeRules, state.ThirdPartyBroadRules} {
		slices.Sort(values)
	}
	return state
}

func windowsRuleMayMatchPort(spec string, port int) bool {
	for _, part := range strings.Split(spec, ",") {
		if start, end, _, ok := parsePortSpec(part); !ok || (port >= start && port <= end) {
			return true
		}
	}
	return false
}

func isConventionalWindowsSSHRule(rule FirewallRuleEvidence) bool {
	return (rule.Name == "OpenSSH-Server-In-TCP" || rule.Name == "sshd") &&
		strings.EqualFold(rule.PolicySource, "Local") && rule.ExactPort && rule.LocalPort == "22" &&
		(rule.Protocol == "TCP" || rule.Protocol == "6")
}

var appContainerPackageSID = regexp.MustCompile(`(?i)^S-1-15-2-(?:[0-9]+-)*[0-9]+$`)

func windowsUnscoped(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	return value == "" || value == "any" || value == "*"
}

// windowsRuleCannotReachSshd reports whether a Windows firewall rule is bound
// to a program, app container, or service that is definitely not the SSH
// daemon. Such a rule can never deliver inbound traffic to sshd, regardless of
// how broad its protocol/port scope looks.
func windowsRuleCannotReachSshd(program, pkg, service string) bool {
	if appContainerPackageSID.MatchString(strings.TrimSpace(pkg)) {
		return true
	}
	program = strings.ReplaceAll(strings.Trim(strings.TrimSpace(program), "\""), "\\", "/")
	if !windowsUnscoped(program) && !strings.EqualFold(program[strings.LastIndex(program, "/")+1:], "sshd.exe") {
		return true
	}
	return !windowsUnscoped(service) && !strings.EqualFold(strings.TrimSpace(service), "sshd")
}

// managedFirewallRulePort reports whether a rule name belongs to the managed
// rule family and which SSH port it was created for.
func managedFirewallRulePort(name string) (int, bool) {
	const prefix = "SSH-Launchpad-TCP-"
	if !strings.HasPrefix(name, prefix) {
		return 0, false
	}
	port, err := strconv.Atoi(strings.TrimPrefix(name, prefix))
	if err != nil || port <= 0 || port > 65535 {
		return 0, false
	}
	return port, true
}

// isThirdPartyBroadRule recognises an any-port inbound rule that a
// well-known third-party product installs and that Apply must not treat as
// unexplained SSH exposure. Tailscale creates one such rule ("Tailscale-In")
// per relevant firewall profile; it admits every port from those profiles, so
// it is reported as a warning instead of silently expanding the managed scope.
func isThirdPartyBroadRule(displayName, protocol, localPort, scope, program, pkg, service string) bool {
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(displayName)), "tailscale-") {
		return false
	}
	unscoped := func(value string) bool {
		value = strings.ToLower(strings.TrimSpace(value))
		return value == "" || value == "any" || value == "*"
	}
	if !unscoped(program) || !unscoped(pkg) || !unscoped(service) {
		return false
	}
	if !unscoped(localPort) || !broadFirewallScope(scope) {
		return false
	}
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	return protocol == "any" || protocol == "256"
}

func portSpecIncludes(startText, endText string, target int) bool {
	start, end, _, ok := parsePortSpec(startText)
	if endText != "" {
		start, end, _, ok = parsePortSpec(startText + "-" + endText)
	}
	return ok && target >= start && target <= end
}

func parsePortSpec(value string) (start, end int, exact, ok bool) {
	parts := strings.SplitN(strings.TrimSpace(value), "-", 2)
	if len(parts) == 0 || len(parts) > 2 {
		return 0, 0, false, false
	}
	start, err := strconv.Atoi(parts[0])
	if err != nil || start < 1 || start > 65535 {
		return 0, 0, false, false
	}
	end = start
	exact = true
	if len(parts) == 2 {
		end, err = strconv.Atoi(parts[1])
		if err != nil || end < start || end > 65535 {
			return 0, 0, false, false
		}
		exact = start == end
	}
	return start, end, exact, true
}

func broadFirewallScope(scope string) bool {
	for _, value := range strings.Split(scope, ",") {
		switch normalizeFirewallScope(value) {
		case "", "any", "*", "0.0.0.0/0", "::/0":
			return true
		}
	}
	return false
}
