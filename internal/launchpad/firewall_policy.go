package launchpad

import "strings"

func planFirewall(plan *Plan, profile Profile, snapshot Snapshot) {
	policy := profile.firewallPolicy()
	state := snapshot.Firewall
	if policy == FirewallNone {
		plan.Warnings = append(plan.Warnings, "Firewall not managed by request. Confirm network exposure independently; SSH remains public-key only.")
		return
	}
	if snapshot.Platform == PlatformLinux || snapshot.Platform == PlatformWSL {
		for _, probeError := range snapshot.ProbeErrors {
			if reason, ok := strings.CutPrefix(probeError, "firewall: "); ok && reason != "" {
				plan.Blockers = append(plan.Blockers, "Firewall check failed: "+reason)
				return
			}
		}
	}
	scopes := exposureScopes(profile, snapshot)
	if policy == FirewallScopedAssist {
		plan.Warnings = append(plan.Warnings, "Scoped assist verifies the scoped allow rule only. Foreign or centrally managed rules are preserved and can allow additional access.")
		// Diagnostic inventories can time out independently of this narrow
		// check. They stay in Snapshot, outside the confirmed plan digest.
		if scopedFirewallMatches(state, scopes, profile, snapshot.Platform) {
			return
		}
	} else if firewallMatches(state, profile, snapshot) && len(state.ThirdPartyBroadRules) == 0 {
		return
	}
	addBlocker := func(message string) { plan.Blockers = append(plan.Blockers, message) }
	switch {
	case !state.Checked:
		addBlocker("The firewall state could not be verified. Apply is blocked until Check can read the required port-and-scope rule evidence.")
	case !supportedFirewallProvider(snapshot.Platform, state.Provider):
		addBlocker("No supported firewall provider is available for this target; SSH exposure cannot be verified safely.")
	case snapshot.Platform == PlatformMacOS:
		addBlocker("The macOS application firewall has no port-and-CIDR allow interface. Configure exposure independently and explicitly choose firewallPolicy none.")
	case state.ManagedConflict:
		addBlocker("The managed firewall rule is inconsistent or belongs to another policy store. Review it manually before Apply.")
	case len(scopes) == 0:
		addBlocker("No safe source network could be detected for the requested exposure mode. Choose explicit CIDRs or connect to the intended network.")
	case policy == FirewallScopedAssist && scopedRuleDrift(state.PartialScopes, scopes):
		addBlocker("A requested scoped rule exists only in the active or permanent firewalld store. Reconcile just that rule before Apply.")
	case policy == FirewallStrict && !state.Enabled:
		addBlocker("The firewall must be enabled on every relevant profile with a blocking default inbound policy.")
	case policy == FirewallStrict && (len(state.UnresolvedBroadRules) > 0 || len(state.ThirdPartyBroadRules) > 0):
		addBlocker("Foreign broad inbound firewall rules expose SSH; review them manually before Apply: " + strings.Join(uniqueStrings(append(append([]string(nil), state.UnresolvedBroadRules...), state.ThirdPartyBroadRules...)), ", "))
	case policy == FirewallStrict && len(state.PortRangeRules) > 0:
		addBlocker("Existing inbound firewall rules cover a range of ports that includes SSH. Replace or narrow them before Apply: " + strings.Join(state.PortRangeRules, ", "))
	case policy == FirewallStrict && state.BroadExposure && !(snapshot.Platform == PlatformWindows && (len(state.ConflictingRules) > 0 || (len(state.ManagedScopes) > 0 && broadFirewallScope(strings.Join(state.ManagedScopes, ","))))):
		addBlocker("An existing broad inbound rule exposes the SSH port and cannot be safely remediated automatically. Restrict or remove it before Apply.")
	case policy == FirewallStrict && hasUnexpectedFirewallScopes(state, scopes, snapshot.Platform == PlatformWindows && len(state.ConflictingRules) > 0):
		addBlocker("Existing inbound rules expose the SSH port to source networks outside the requested scope. Review and remove those rules before Apply.")
	default:
		action := configureFirewallAction(profile, snapshot, scopes)
		if len(action.Command) == 0 {
			addBlocker(action.Reason)
		} else {
			plan.Actions = append(plan.Actions, action)
		}
	}
}

func scopedFirewallMatches(state FirewallState, scopes []string, profile Profile, platform Platform) bool {
	if !state.Checked || state.ManagedConflict || !supportedFirewallProvider(platform, state.Provider) ||
		!containsInt(state.Ports, profile.SSH.Port) || len(state.ConflictingRules) != 0 || len(state.StaleManagedRules) != 0 || scopedRuleDrift(state.PartialScopes, scopes) {
		return false
	}
	desired, managed := firewallScopeSet(scopes), firewallScopeSet(state.ManagedScopes)
	if len(desired) == 0 || (platform == PlatformWindows && len(desired) != len(managed)) {
		return false
	}
	for scope := range desired {
		if !managed[scope] {
			return false
		}
	}
	return true
}

func scopedRuleDrift(drifted, desired []string) bool {
	want := firewallScopeSet(desired)
	for scope := range firewallScopeSet(drifted) {
		if want[scope] {
			return true
		}
	}
	return false
}
