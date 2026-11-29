package launchpad

import (
	"strings"
	"testing"

	"github.com/Shallow-dusty/ssh-launchpad/internal/components"
)

func TestComponentPlanningIsDeclarativeAndOfflineFirst(t *testing.T) {
	p := DefaultProfile()
	p.Download.OfflineDir = "unmaterialized-cache-fixture"
	s := healthySnapshot(PlatformWindows)
	s.Arch = "amd64"
	s.SSHServer, s.SSHService = Capability{}, ServiceState{}
	got := (Planner{}).Build(p, s)
	if len(got.Blockers) != 0 || len(got.Actions) != 1 {
		t.Fatalf("unsupported component fallback: %+v", got)
	}
	a := got.Actions[0]
	if a.Operation != "install_ssh" || a.Params["provider"] != components.MSIOfficial || a.Params["sha256"] == "" ||
		a.Command[0] != componentCommand || !strings.Contains(a.Command[1], "Win64") {
		t.Fatalf("planner did not pin official OpenSSH MSI: %+v", a)
	}
	p.Download.OfflineDir = ""
	p.Download.OpenSSHProvider = components.WindowsCapability
	got = (Planner{}).Build(p, s)
	if len(got.Actions) != 1 || !strings.Contains(strings.Join(got.Actions[0].Command, " "), "Add-WindowsCapability") {
		t.Fatalf("Windows Capability path removed: %+v", got)
	}
	p.Components = []string{components.SSHHardening}
	got = (Planner{}).Build(p, s)
	if len(got.Actions) != 0 || !strings.Contains(strings.Join(got.Blockers, " "), "OpenSSH component is disabled") {
		t.Fatalf("an unchecked component was installed: %+v", got)
	}
	p.Components = []string{components.Telemetry}
	got = (Planner{}).Build(p, s)
	if !got.NoChanges || len(got.Actions) != 0 {
		t.Fatalf("telemetry-only selection planned system changes: %+v", got)
	}
}

func TestManagedMacOSAndWindowsTailscaleUsePinnedPlatforms(t *testing.T) {
	for _, tc := range []struct {
		platform Platform
		provider string
		namePart string
	}{
		{PlatformWindows, components.MSIOfficial, "arm64.msi"},
		{PlatformMacOS, components.PKGOfficial, "macos.pkg"},
	} {
		p := DefaultProfile()
		p.Transport.Install = true
		s := healthySnapshot(tc.platform)
		s.Arch, s.Tailscale = "arm64", TransportState{}
		got := (Planner{}).Build(p, s)
		if len(got.Actions) != 1 || len(got.Blockers) != 0 {
			t.Fatalf("expected one phased transport install: %+v", got)
		}
		a := got.Actions[0]
		if a.Params["provider"] != tc.provider || a.Params["sha256"] == "" || !strings.HasSuffix(a.Command[1], tc.namePart) {
			t.Fatalf("wrong verified installer metadata: %+v", a)
		}
	}
}
