package launchpad

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPackageManagerMatchesPlatform(t *testing.T) {
	for _, tt := range []struct {
		platform Platform
		present  []string
		want     string
	}{
		{PlatformLinux, []string{"winget", "brew", "apt-get"}, "apt-get"},
		{PlatformWSL, []string{"brew", "dnf"}, "dnf"},
		{PlatformLinux, []string{"brew"}, ""},
		{PlatformMacOS, []string{"winget", "brew"}, "brew"},
		{PlatformWindows, []string{"brew", "winget"}, "winget"},
	} {
		got := detectPackageManager(tt.platform, func(name string) (string, error) {
			if slices.Contains(tt.present, name) {
				return name, nil
			}
			return "", errors.New("not installed")
		})
		if got != tt.want {
			t.Errorf("%s, %v: got %q, want %q", tt.platform, tt.present, got, tt.want)
		}
	}
	if a := installSSHAction(DefaultProfile(), Snapshot{Platform: PlatformLinux, PackageManager: "brew"}); len(a.Command) != 0 || !strings.Contains(a.Reason, "native Linux package manager") {
		t.Fatalf("expected unsupported provider to block: %+v", a)
	}
}

func TestLinuxTailscaleInstallFailureHasNextSteps(t *testing.T) {
	profile := DefaultProfile()
	profile.Download.Strategy = "package-manager"
	action := installTailscaleAction(profile, Snapshot{Platform: PlatformLinux, PackageManager: "apt-get", tailscalePackageAvailable: true})
	runner := &recordingRunner{failAt: 1, failure: errors.New("exit status 1")}
	executor := Executor{Runner: runner, AdministratorCheck: func(context.Context, Platform) bool { return true }}
	report, err := executor.Apply(context.Background(), profile, Plan{Platform: PlatformLinux, Actions: []Action{action}}, ApplyOptions{Confirmed: true, JournalDir: t.TempDir()})
	if err == nil || report.Success || len(report.Results) != 1 || !strings.Contains(report.Error, "Tailscale package installation failed") || !strings.Contains(report.Error, linuxTailscalePrerequisite) {
		t.Fatalf("missing actionable install failure: %+v (%v)", report, err)
	}
}

func TestLinuxTailscaledStartedBeforeAuthOnlyWhenSelected(t *testing.T) {
	p := DefaultProfile()
	p.Transport.Install, p.Transport.AuthKey = true, "test-only"
	p.Download.Strategy = "package-manager"
	for _, installed := range []bool{false, true} {
		s := healthySnapshot(PlatformLinux)
		s.tailscalePackageAvailable, s.systemdBooted, s.PackageManager = true, true, "dnf"
		s.Tailscale = TransportState{Installed: installed}
		s.tailscaledInactive = installed
		plan := (Planner{}).Build(p, s)
		var operations []string
		for _, a := range plan.Actions {
			operations = append(operations, a.Operation)
		}
		if installed {
			if len(operations) != 0 || len(plan.Blockers) == 0 {
				t.Fatal("must inspect existing membership after manual startup", plan)
			}
		} else if start := slices.Index(operations, "enable_tailscaled"); start != 1 || operations[0] != "install_tailscale" || slices.Index(operations, "authenticate_tailscale") != start+1 {
			t.Fatal(operations)
		}
		s.Tailscale.Online = true
		for _, a := range (Planner{}).Build(p, s).Actions {
			if a.Operation == "enable_tailscaled" {
				t.Fatal("changed online transport")
			}
		}
	}
}

func TestAPTTailscalePrerequisite(t *testing.T) {
	p := DefaultProfile()
	p.Transport.Install = true
	p.Download.Strategy = "package-manager"
	for _, tt := range []struct {
		name, manager, out string
		err                error
		canInstall         bool
	}{
		{name: "candidate", manager: "apt-get", out: "Package: tailscale\nVersion: 1.0\n", canInstall: true},
		{name: "missing", manager: "apt-get", out: "N: Unable to locate package tailscale\n"},
		{name: "probe failed", manager: "apt-get", out: "Package: tailscale\n", err: errors.New("failed")},
		{name: "rpm missing candidate", manager: "dnf"},
		{name: "rpm candidate", manager: "dnf", out: "Available Packages\ntailscale.x86_64   1.90.0-1    tailscale-stable\n", canInstall: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := Snapshot{Platform: PlatformLinux, systemdBooted: true, PackageManager: tt.manager}
			if tt.manager == "apt-get" {
				s.tailscalePackageAvailable = probeAPTTailscalePackage(context.Background(), func(_ context.Context, _ time.Duration, cmd string, args ...string) ([]byte, error) {
					if cmd != "apt-cache" || !slices.Equal(args, []string{"-o", "Dir::Cache::pkgcache=", "-o", "Dir::Cache::srcpkgcache=", "--no-all-versions", "show", "tailscale"}) {
						t.Fatalf("unexpected probe command: %s %v", cmd, args)
					}
					return []byte(tt.out), tt.err
				})
			} else {
				s.tailscalePackageAvailable = probeRPMTailscalePackage(context.Background(), tt.manager, func(_ context.Context, _ time.Duration, cmd string, args ...string) ([]byte, error) {
					if cmd != tt.manager || !slices.Contains(args, "--cacheonly") || !slices.Contains(args, "--noplugins") || !slices.Contains(args, "--available") {
						t.Fatal(cmd, args)
					}
					return []byte(tt.out), tt.err
				})
			}
			plan := (Planner{}).Build(p, s)
			if tt.canInstall {
				if len(plan.Blockers) != 0 || len(plan.Actions) != 2 || !slices.Equal(plan.Actions[1].Command, []string{"systemctl", "enable", "--now", "tailscaled.service"}) || !slices.Equal(plan.Actions[0].Command, []string{tt.manager, "install", "-y", "tailscale"}) {
					t.Fatalf("unexpected install plan: %+v", plan)
				}
			} else if len(plan.Actions) != 0 || len(plan.Blockers) != 1 || !strings.Contains(plan.Blockers[0], "https://tailscale.com/kb/1031/install-linux") {
				t.Fatalf("expected actionable prerequisite: %+v", plan)
			}
		})
	}
}
