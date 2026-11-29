package launchpad

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const rockyPublicZone = `public (active)
  target: default
  icmp-block-inversion: no
  interfaces: eth0
  sources:
  services: cockpit dhcpv6-client ssh
  ports:
  protocols:
  forward: yes
  masquerade: no
  forward-ports:
  source-ports:
  icmp-blocks:
  rich rules:`

const rockyIPv6Policy = `allow-host-ipv6 (active)
  priority: -15000
  target: CONTINUE
  ingress-zones: ANY
  egress-zones: HOST
  services:
  ports:
  protocols:
  masquerade: no
  forward-ports:
  source-ports:
  icmp-blocks:
  rich rules:
    rule family="ipv6" icmp-type name="neighbour-advertisement" accept
    rule family="ipv6" icmp-type name="neighbour-solicitation" accept
    rule family="ipv6" icmp-type name="router-advertisement" accept
    rule family="ipv6" icmp-type name="redirect" accept
    rule family="ipv6" icmp-type name="mld-listener-done" accept
    rule family="ipv6" icmp-type name="mld-listener-query" accept
    rule family="ipv6" icmp-type name="mld-listener-report" accept
    rule family="ipv6" icmp-type name="mld2-listener-report" accept`

func rockyFirewalldQueries() map[string]string {
	fixture := map[string]string{
		"--get-default-zone":                          "public",
		"--get-active-zones":                          "public\n  interfaces: eth0",
		"--get-active-policies":                       "allow-host-ipv6\n  ingress-zones: ANY\n  egress-zones: HOST",
		"--permanent --get-policies":                  "allow-host-ipv6",
		"--info-policy=allow-host-ipv6":               rockyIPv6Policy,
		"--permanent --info-policy=allow-host-ipv6":   rockyIPv6Policy,
		"--direct --get-all-rules":                    "",
		"--direct --get-all-passthroughs":             "",
		"--permanent --direct --get-all-rules":        "",
		"--permanent --direct --get-all-passthroughs": "",
		"--zone=public --list-all":                    rockyPublicZone,
		"--permanent --zone=public --list-all": strings.NewReplacer(
			"public (active)", "public", "interfaces: eth0", "interfaces:").Replace(rockyPublicZone),
	}
	for _, svc := range []struct{ name, ports, destination string }{
		{"ssh", "22/tcp", ""}, {"cockpit", "9090/tcp", ""}, {"dhcpv6-client", "546/udp", "ipv6:fe80::/64"},
	} {
		key := "--info-service=" + svc.name
		fixture[key] = fmt.Sprintf("%s\n  ports: %s\n  protocols:\n  source-ports:\n  modules:\n  destination: %s\n  includes:\n  helpers:", svc.name, svc.ports, svc.destination)
		fixture["--permanent "+key] = fixture[key]
	}
	return fixture
}

func queryFirewalldFixture(fixture map[string]string) firewalldQuery {
	return func(args ...string) (string, error) {
		key := strings.Join(args, " ")
		if out, ok := fixture[key]; ok {
			return out, nil
		}
		return "", fmt.Errorf("unsupported command: %s", key)
	}
}

func TestStrictFirewalldStockRocky(t *testing.T) {
	for _, tc := range []struct {
		port  int
		broad string
	}{{2222, ""}, {22, "service ssh (22/tcp)"}, {9090, "service cockpit (9090/tcp)"}, {546, ""}} {
		t.Run(fmt.Sprint(tc.port), func(t *testing.T) {
			p := DefaultProfile()
			p.SSH.Port = tc.port
			s := healthySnapshot(PlatformLinux)
			s.selinuxValidatedPort = tc.port
			var err error
			s.Firewall, err = inspectFirewalld(tc.port, queryFirewalldFixture(rockyFirewalldQueries()))
			if err != nil || !s.Firewall.Checked || !s.Firewall.Enabled {
				t.Fatalf("stock inventory: %+v, %v", s.Firewall, err)
			}
			plan := (Planner{}).Build(p, s)
			if tc.broad != "" {
				if !strings.Contains(strings.Join(plan.Blockers, "\n"), tc.broad) {
					t.Fatalf("stock broad service must block: %+v", plan)
				}
				return
			}
			if len(plan.Blockers) != 0 {
				t.Fatalf("stock services unrelated to the requested port should not block: %v", plan.Blockers)
			}
			for _, action := range plan.Actions {
				if action.Operation != "configure_firewall" {
					continue
				}
				for verb, args := range map[string][]string{"add": action.Command, "remove": action.RollbackCommand} {
					script := strings.Join(args, " ")
					if strings.Contains(script, "--reload") || !strings.Contains(script, "firewall-cmd --permanent --"+verb+"-rich-rule") || !strings.Contains(script, "firewall-cmd --"+verb+"-rich-rule") {
						t.Fatalf("must change both rich rule stores without reloading: %s", script)
					}
				}
				return
			}
			t.Fatal("expected a scoped rule action")
		})
	}
}

func TestStrictFirewalldRejectsUnsupportedOrUnreadableInventory(t *testing.T) {
	for _, tc := range []struct {
		name, key, old, new, reason string
		both                        bool
	}{
		{name: "other active policy", key: "--get-active-policies", old: "allow-host-ipv6", new: "other", reason: "active policies"},
		{name: "modified stock policy", key: "--info-policy=allow-host-ipv6", old: "icmp-type name=\"redirect\"", new: "port port=\"2222\" protocol=\"tcp\"", reason: "unsupported rich rule", both: true},
		{name: "permanent policy", key: "--permanent --get-policies", old: "allow-host-ipv6", new: "allow-host-ipv6 other", reason: "policy inventories differ"},
		{name: "second zone", key: "--get-active-zones", old: "eth0", new: "eth0\ntrusted\n  interfaces: eth1", reason: "exactly one active zone"},
		{name: "accept target", key: "--zone=public --list-all", old: "target: default", new: "target: ACCEPT", reason: "non-blocking or unknown target", both: true},
		{name: "drift", key: "--permanent --zone=public --list-all", old: "ports:\n", new: "ports: 2222/tcp\n", reason: "runtime/permanent drift"},
		{name: "missing target", key: "--zone=public --list-all", old: "  target: default\n", reason: "missing inventory field"},
		{name: "unsupported service", key: "--info-service=ssh", old: "22/tcp", new: "22/tcp 2222/tcp", reason: "not a supported stock definition", both: true},
		{name: "service drift", key: "--info-service=ssh", old: "22/tcp", new: "2222/tcp", reason: "runtime/permanent drift in service ssh"},
		{name: "permanent direct", key: "--permanent --direct --get-all-passthroughs", new: "non-empty", reason: "direct rules or passthroughs"},
		{name: "runtime read error", key: "--zone=public --list-all", reason: "read firewalld runtime zone public: unsupported command"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := rockyFirewalldQueries()
			if tc.old == "" && tc.new == "" {
				delete(fixture, tc.key)
			} else {
				fixture[tc.key] = strings.Replace(fixture[tc.key], tc.old, tc.new, 1)
				if tc.both {
					key := "--permanent " + tc.key
					fixture[key] = strings.Replace(fixture[key], tc.old, tc.new, 1)
				}
			}
			state, err := inspectFirewalld(2222, queryFirewalldFixture(fixture))
			assertLinuxFirewallBlocker(t, state, err, tc.reason)
		})
	}
}

func assertLinuxFirewallBlocker(t *testing.T, state FirewallState, err error, reason string) {
	t.Helper()
	if err == nil || state.Checked || !strings.Contains(err.Error(), reason) {
		t.Fatalf("want %q, got state %+v, %v", reason, state, err)
	}
	s := healthySnapshot(PlatformLinux)
	s.Firewall = state
	s.ProbeErrors = []string{"firewall: " + err.Error()}
	plan := (Planner{}).Build(DefaultProfile(), s)
	if !strings.Contains(strings.Join(plan.Blockers, "\n"), reason) {
		t.Fatalf("probe explanation not surfaced in plan: %v", plan.Blockers)
	}
}

func TestUFWInactivePlanDiagnostic(t *testing.T) {
	state, err := parseUFWInventory("Status: inactive\n", 22)
	assertLinuxFirewallBlocker(t, state, err, "UFW is installed but inactive")
	state, err = parseUFWInventory("Status: unknown\n# status: active\n", 22)
	assertLinuxFirewallBlocker(t, state, err, "UFW status is unreadable")
}

func TestSELinuxCustomPortPlanning(t *testing.T) {
	for _, tc := range []struct {
		name, enforce, filesystems, ports, reason string
		wantList                                  bool
	}{
		{name: "disabled", filesystems: "nodev\tsysfs\n\text4\n"},
		{name: "unknown", filesystems: "nodev\tselinuxfs\n", reason: "enforcement state could not be read"},
		{name: "permissive", enforce: "0\n"},
		{name: "unreadable mode", enforce: "unknown\n", reason: "could not be interpreted"},
		{name: "TCP match", enforce: "1\n", ports: "ssh_port_t  tcp  22, 2222\n", wantList: true},
		{name: "TCP range", enforce: "1\n", ports: "ssh_port_t tcp 22, 2220-2224\n", wantList: true},
		{name: "unlabeled or UDP only", enforce: "1\n", ports: "ssh_port_t tcp 22\nssh_port_t udp 2222\n", reason: "not listed under ssh_port_t", wantList: true},
		{name: "unreadable inventory", enforce: "1\n", reason: "could not be checked with semanage port -l", wantList: true},
		{name: "malformed inventory", enforce: "1\n", ports: "ssh_port_t tcp 22 22\n", reason: "inventory is unreadable", wantList: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, value := range map[string]string{"enforce": tc.enforce, "filesystems": tc.filesystems, "ports": tc.ports} {
				if value != "" {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			listed := false
			err := inspectSELinuxPort(2222, func(path string) ([]byte, error) {
				return os.ReadFile(filepath.Join(dir, filepath.Base(path)))
			}, func() ([]byte, error) {
				listed = true
				return os.ReadFile(filepath.Join(dir, "ports"))
			})
			if listed != tc.wantList || (err == nil) != (tc.reason == "") || (err != nil && !strings.Contains(err.Error(), tc.reason)) {
				t.Fatalf("unexpected SELinux evidence: listed=%v, err=%v", listed, err)
			}
			p := DefaultProfile()
			p.SSH.Port, p.Exposure.FirewallPolicy = 2222, FirewallNone
			s := healthySnapshot(PlatformLinux)
			if err != nil {
				s.selinuxPortError = err.Error()
			} else {
				s.selinuxValidatedPort = p.SSH.Port
			}
			plan := (Planner{}).Build(p, s)
			if err != nil && (len(plan.Actions) != 0 || !strings.Contains(strings.Join(plan.Blockers, "\n"), tc.reason)) {
				t.Fatalf("unsafe or unexplained plan: %+v", plan)
			}
			if err == nil && (len(plan.Blockers) != 0 || len(plan.Actions) != 1 || plan.Actions[0].Operation != "configure_sshd") {
				t.Fatalf("expected SSH-only change with validated evidence: %+v", plan)
			}
		})
	}
}
