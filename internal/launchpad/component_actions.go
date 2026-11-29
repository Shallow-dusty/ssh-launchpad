package launchpad

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/components"
)

const componentCommand = "__ssh_launchpad_verified_component__"

func pinnedComponentAction(a Action, id string, snapshot Snapshot, msiOptions ...string) Action {
	catalog, err := components.Embedded()
	if err != nil {
		a.Reason = "The embedded official component catalog could not be loaded."
		return a
	}
	arch := snapshot.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}
	platform := string(snapshot.Platform) + "/" + arch
	variant, ok := catalog.OfficialAsset(id, platform)
	if !ok {
		a.Reason = "No pinned official installer is available for " + platform + ". Choose the supported system package manager."
		return a
	}
	a.Command = append([]string{componentCommand, variant.Artifact.Name}, msiOptions...)
	a.Params = map[string]string{
		"component": id, "platform": platform, "provider": variant.Provider,
		"version": variant.Version, "sha256": variant.Artifact.SHA256,
	}
	if variant.Provider == components.MSIOfficial {
		a.Params["msiPublisher"] = variant.Artifact.Publisher
	}
	a.Reason = "Use the pinned official artifact (including a verified offline copy when available): " + variant.Artifact.Name
	return a
}

func (e Executor) stageApplyArtifact(ctx context.Context, action Action, materialized []string, profile Profile, platform Platform, journalDir string, report *Report) ([]string, func(), error) {
	if len(materialized) == 0 || materialized[0] != componentCommand {
		return stageVerifiedActionArtifact(action, materialized, journalDir, report.ID)
	}
	catalog, err := components.Embedded()
	if err != nil {
		return nil, func() {}, &artifactVerificationError{cause: err}
	}
	variant, ok := catalog.OfficialAsset(action.Params["component"], action.Params["platform"])
	if !ok || !strings.HasPrefix(action.Params["platform"], string(platform)+"/") ||
		variant.Provider != action.Params["provider"] || variant.Version != action.Params["version"] ||
		variant.Artifact.SHA256 != action.Params["sha256"] || len(materialized) < 2 || materialized[1] != variant.Artifact.Name {
		return nil, func() {}, &artifactVerificationError{cause: errors.New("planned component is outside the embedded artifact catalog")}
	}
	last := time.Time{}
	progress := func(received, total int64) {
		now := time.Now()
		if received != total && now.Sub(last) < time.Second {
			return
		}
		if received == total && now.Sub(last) < 100*time.Millisecond {
			return
		}
		last = now
		e.emit(StageApply, action.ID, "download_progress", fmt.Sprintf("Verified component transfer: %d / %d bytes", received, total), report)
	}
	if !slices.Contains([]string{"official", "package-manager", "offline"}, profile.Download.Strategy) {
		return nil, func() {}, &artifactVerificationError{cause: errors.New("official component action does not support this download strategy")}
	}
	data, cleanup, err := components.Acquire(ctx, *variant.Artifact, profile.Download.OfflineDir, profile.Download.Retries, progress)
	if err != nil {
		return nil, cleanup, &artifactVerificationError{cause: err}
	}
	message := "Official component downloaded and hashed."
	if data.FromCache {
		message = "Offline component copied to private staging and hashed."
	}
	e.emit(StageApply, action.ID, "download_verified", message, report)
	switch variant.Provider {
	case components.MSIOfficial:
		return append([]string{data.Path}, materialized[2:]...), cleanup, nil
	case components.PKGOfficial:
		return []string{"/usr/sbin/installer", "-pkg", data.Path, "-target", "/"}, cleanup, nil
	default:
		cleanup()
		return nil, func() {}, &artifactVerificationError{cause: errors.New("unsupported pinned installer provider")}
	}
}
