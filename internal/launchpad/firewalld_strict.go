package launchpad

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"time"
)

type firewalldQuery func(...string) (string, error)

func probeFirewalld(ctx context.Context, port int) (FirewallState, error) {
	return inspectFirewalld(port, func(args ...string) (string, error) {
		out, err := runCommand(ctx, 8*time.Second, "firewall-cmd", args...)
		return strings.TrimSpace(string(out)), err
	})
}

var firewalldZoneName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func inspectFirewalld(port int, query firewalldQuery) (FirewallState, error) {
	s := FirewallState{Provider: "firewall-cmd"}
	zones, err := query("--get-active-zones")
	if err != nil {
		return s, fmt.Errorf("read firewalld active zones: %w", err)
	}
	var active []string
	for _, line := range strings.Split(zones, "\n") {
		if line != "" && line[0] != ' ' && line[0] != '\t' {
			active = append(active, strings.TrimSpace(line))
		}
	}
	zone, err := query("--get-default-zone")
	if err != nil {
		return s, fmt.Errorf("read firewalld default zone: %w", err)
	}
	if len(active) != 1 || active[0] != zone || !firewalldZoneName.MatchString(zone) {
		return s, fmt.Errorf("firewalld strict mode requires exactly one active zone, matching the default zone")
	}
	if err := auditFirewalldPolicies(query); err != nil {
		return s, err
	}
	for _, store := range [][]string{nil, {"--permanent"}} {
		for _, flag := range []string{"--get-all-rules", "--get-all-passthroughs"} {
			args := append(append([]string(nil), store...), "--direct", flag)
			value, err := query(args...)
			if err != nil {
				return s, fmt.Errorf("read firewalld direct inventory (%s): %w", strings.Join(args, " "), err)
			}
			if value != "" {
				return s, fmt.Errorf("firewalld direct rules or passthroughs require manual review (%s)", strings.Join(args, " "))
			}
		}
	}
	// --get-target is permanent-only on firewalld 1.3. Use --list-all to
	// inspect the *effective* target and the rest of each zone inventory.
	zoneFields, err := firewalldStores(query, zone, "zone", "--zone="+zone, "--list-all")
	if err != nil {
		return s, err
	}
	switch zoneFields["target"] {
	case "default", "DROP", "REJECT":
	default:
		return s, fmt.Errorf("firewalld zone %s has a non-blocking or unknown target %q", zone, zoneFields["target"])
	}
	if !firewalldFieldsSupported(zoneFields, "sources|protocols|forward-ports|source-ports|icmp-blocks", "masquerade|icmp-block-inversion") ||
		(zoneFields["forward"] != "yes" && zoneFields["forward"] != "no") {
		return s, fmt.Errorf("firewalld zone %s has unsupported settings; review sources, forwarding, NAT, protocols and ICMP settings", zone)
	}
	for _, name := range strings.Fields(zoneFields["services"]) {
		if !firewalldZoneName.MatchString(name) {
			return s, fmt.Errorf("firewalld zone %s has an invalid service name", zone)
		}
		fields, err := firewalldStores(query, name, "service", "--info-service="+name)
		if err != nil {
			return s, err
		}
		if !firewalldFieldsSupported(fields, "protocols|source-ports|modules|includes|helpers", "") || !stockFirewalldService(name, fields["ports"], fields["destination"]) {
			return s, fmt.Errorf("firewalld service %s is not a supported stock definition; review its exposure before Apply", name)
		}
		if err := inspectFirewalldPorts(&s, fields["ports"], port, name); err != nil {
			return s, err
		}
	}
	if err := inspectFirewalldPorts(&s, zoneFields["ports"], port, ""); err != nil {
		return s, err
	}
	parsed, err := parseRichRules(zoneFields["rich rules"], port)
	if err != nil {
		return s, fmt.Errorf("firewalld rich rules: %w", err)
	}
	if len(parsed.Ports) != 0 {
		s.Ports = []int{port}
	}
	s.Scopes = parsed.Scopes
	s.BroadExposure = s.BroadExposure || parsed.BroadExposure
	s.PortRangeRules = append(s.PortRangeRules, parsed.PortRangeRules...)
	s.Checked, s.Enabled = true, true
	return s, nil
}

func stockFirewalldService(name, ports, destination string) bool {
	switch name {
	case "ssh":
		return ports == "22/tcp" && destination == ""
	case "cockpit":
		return ports == "9090/tcp" && destination == ""
	case "dhcpv6-client":
		return ports == "546/udp" && destination == "ipv6:fe80::/64"
	default:
		return false
	}
}

func inspectFirewalldPorts(s *FirewallState, ports string, port int, service string) error {
	for _, value := range strings.Fields(ports) {
		spec, proto, split := strings.Cut(value, "/")
		start, end, exact, valid := parsePortSpec(spec)
		if !split || !valid || (proto != "tcp" && proto != "udp" && proto != "sctp" && proto != "dccp") {
			return fmt.Errorf("firewalld has an unsupported port entry %q", value)
		}
		if proto == "tcp" && port >= start && port <= end {
			s.Ports, s.BroadExposure = []int{port}, true
			if service != "" {
				s.UnresolvedBroadRules = append(s.UnresolvedBroadRules, "firewalld service "+service+" ("+value+")")
			} else if !exact {
				s.PortRangeRules = append(s.PortRangeRules, value)
			}
		}
	}
	return nil
}

func auditFirewalldPolicies(query firewalldQuery) error {
	const stock = "allow-host-ipv6"
	active, err := query("--get-active-policies")
	if err != nil {
		return fmt.Errorf("read firewalld active policies: %w", err)
	}
	if active != "" {
		fields, parseErr := parseFirewalldInfo(active, stock, "ingress-zones|egress-zones")
		if parseErr != nil || fields["ingress-zones"] != "ANY" || fields["egress-zones"] != "HOST" {
			return fmt.Errorf("firewalld active policies require manual review: %s", strings.Join(strings.Fields(active), " "))
		}
	}
	persistent, err := query("--permanent", "--get-policies")
	if err != nil {
		return fmt.Errorf("read firewalld permanent policies: %w", err)
	}
	if (active == "" && persistent != "") || (active != "" && persistent != stock) {
		return fmt.Errorf("firewalld active and permanent policy inventories differ or contain unsupported policies")
	}
	if active == "" {
		return nil
	}
	policy, err := firewalldStores(query, stock, "policy", "--info-policy="+stock)
	if err != nil {
		return err
	}
	if policy["target"] != "CONTINUE" || policy["priority"] != "-15000" || policy["ingress-zones"] != "ANY" || policy["egress-zones"] != "HOST" ||
		!firewalldFieldsSupported(policy, "services|ports|protocols|forward-ports|source-ports|icmp-blocks", "masquerade") {
		return fmt.Errorf("firewalld policy %s is not the supported host ICMPv6 policy", stock)
	}
	for _, rule := range strings.Split(policy["rich rules"], "\n") {
		if !firewalldHostIPv6Rule.MatchString(rule) {
			return fmt.Errorf("firewalld policy %s contains an unsupported rich rule", stock)
		}
	}
	return nil
}

var firewalldHostIPv6Rule = regexp.MustCompile(`^rule family="ipv6" icmp-type name="(neighbour-advertisement|neighbour-solicitation|router-advertisement|redirect|mld-listener-done|mld-listener-query|mld-listener-report|mld2-listener-report)" accept$`)

func firewalldFieldsSupported(fields map[string]string, empty, negatives string) bool {
	for _, key := range strings.Split(empty, "|") {
		if key != "" && fields[key] != "" {
			return false
		}
	}
	for _, key := range strings.Split(negatives, "|") {
		if key != "" && fields[key] != "no" {
			return false
		}
	}
	return true
}

// Require the complete known CLI shape. Unknown fields may represent new
// access paths and must be reviewed before this adapter can certify them.
var firewalldCLIFields = map[string]string{
	"zone":    "target|icmp-block-inversion|interfaces|sources|services|ports|protocols|forward|masquerade|forward-ports|source-ports|icmp-blocks|rich rules",
	"policy":  "priority|target|ingress-zones|egress-zones|services|ports|protocols|masquerade|forward-ports|source-ports|icmp-blocks|rich rules",
	"service": "ports|protocols|source-ports|modules|destination|includes|helpers",
}

func firewalldStores(query firewalldQuery, name, kind string, args ...string) (map[string]string, error) {
	read := func(store string, args []string) (map[string]string, error) {
		out, err := query(args...)
		if err != nil {
			return nil, fmt.Errorf("read firewalld %s %s %s: %w", store, kind, name, err)
		}
		fields, err := parseFirewalldInfo(out, name, firewalldCLIFields[kind])
		if err != nil {
			return nil, fmt.Errorf("firewalld %s %s %s: %w", store, kind, name, err)
		}
		return fields, nil
	}
	runtime, err := read("runtime", args)
	if err != nil {
		return nil, err
	}
	permanent, err := read("permanent", append([]string{"--permanent"}, args...))
	if err != nil {
		return nil, err
	}
	// NetworkManager can supply runtime interface bindings. Strict writes
	// both rule stores directly, so no reload replaces those bindings.
	delete(runtime, "interfaces")
	delete(permanent, "interfaces")
	if !maps.Equal(runtime, permanent) {
		return nil, fmt.Errorf("firewalld runtime/permanent drift in %s %s", kind, name)
	}
	return runtime, nil
}

func parseFirewalldInfo(out, name, allowed string) (map[string]string, error) {
	header, body, found := strings.Cut(out, "\n")
	if !found || (header != name && header != name+" (active)") {
		return nil, fmt.Errorf("unexpected inventory header")
	}
	fields := make(map[string]string)
	last := ""
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if last == "rich rules" && strings.HasPrefix(line, "rule ") {
			if fields[last] != "" {
				fields[last] += "\n"
			}
			fields[last] += line
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok || !strings.Contains("|"+allowed+"|", "|"+key+"|") || strings.Contains(key, "|") {
			return nil, fmt.Errorf("unsupported inventory field %q", key)
		}
		if _, exists := fields[key]; exists {
			return nil, fmt.Errorf("duplicate inventory field %q", key)
		}
		fields[key], last = strings.TrimSpace(value), key
	}
	for key := range strings.SplitSeq(allowed, "|") {
		if _, ok := fields[key]; !ok {
			return nil, fmt.Errorf("missing inventory field %q", key)
		}
	}
	return fields, nil
}
