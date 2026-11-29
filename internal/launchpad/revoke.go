package launchpad

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/crypto/ssh"
)

type RevokeOptions struct {
	Confirmed      bool
	NonInteractive bool
	Logout         bool
	LogoutOnly     bool
	DeferLogout    bool
	AllowSelfCut   bool
	FromSSH        bool // positive evidence forwarded by a caller; false never overrides detection
	ExternalVerify string
}

func (e Executor) Revoke(ctx context.Context, id string, options RevokeOptions) (Report, error) {
	report := newReport(StageRevoke, "", time.Now().UTC())
	report.SessionID = id
	fail := func(code int, err error) (Report, error) { return finishReportError(report, code, err) }
	if !ValidSessionID(id) || (options.LogoutOnly && (!options.Logout || options.DeferLogout)) {
		return fail(ExitInvalidProfile, errors.New("invalid session ID or revoke options"))
	}
	if !options.Confirmed {
		return fail(ExitConfirmationRequired, errors.New("confirm that this session should be removed"))
	}
	platform := detectPlatform()
	check := e.AdministratorCheck
	if check == nil {
		check = detectAdministrator
	}
	if !check(ctx, platform) {
		if options.NonInteractive {
			action := UnixSudoRequired
			if platform == PlatformWindows {
				action = WindowsUACRequired
			}
			human := makeHumanAction(platform, action, "")
			human.ResumeCommand = "ssh-launchpad revoke --session " + id + " --yes"
			return humanActionReport(report, human)
		}
		return fail(ExitNeedsElevation, errors.New("session removal requires administrator approval"))
	}
	if options.FromSSH || CurrentSessionIsSSH() {
		if !options.AllowSelfCut {
			return fail(ExitSelfCutBlocked, errors.New("run revoke from a local or independent session; it can cut this SSH connection"))
		}
		if err := preflightExternalVerify(options.ExternalVerify); err != nil {
			return fail(ExitSelfCutBlocked, fmt.Errorf("independent recovery endpoint is required: %w", err))
		}
	}
	ctx, release, err := e.mutationContext(ctx)
	if err != nil {
		return mutationFailure(report, err, options.NonInteractive)
	}
	defer release()
	if err := ensureManifestDirectory(e.sessionDirectory(), e.ManifestDir == ""); err != nil {
		return fail(ExitPartialFailure, err)
	}
	path := filepath.Join(e.sessionDirectory(), id+".json")
	record, err := readSessionManifest(path)
	if err != nil {
		return fail(ExitInvalidProfile, fmt.Errorf("cannot read session manifest: %w", err))
	}
	if e.ManifestDir == "" && record.Platform != platform {
		return fail(ExitInvalidProfile, errors.New("manifest belongs to a different platform"))
	}
	report.ManifestPath = path
	runner := e.Runner
	if runner == nil {
		runner = OSCommandRunner{}
	}
	if record.Status != "revoked" {
		if options.LogoutOnly {
			return fail(ExitConfirmationRequired, errors.New("restore SSH and firewall changes before the logout phase"))
		}
		// Remove the temporary key before restoring shared authentication or
		// opening a previous firewall scope. Preexisting lines are preserved.
		for _, keyPath := range record.AuthorizedKeysPaths {
			if err := removeSessionKeys(keyPath, keyMarker(id)); err != nil {
				return fail(ExitPartialFailure, fmt.Errorf("remove marked public keys: %w", err))
			}
		}
		for i := len(record.Steps) - 1; i >= 0; i-- {
			step := &record.Steps[i]
			if step.Restored || len(step.Rollback) == 0 {
				continue
			}
			if step.Operation == "configure_sshd" {
				current, err := fileState(step.Path)
				if err != nil {
					return fail(ExitPartialFailure, err)
				}
				if current == step.Before && current != step.After {
					// Already restored, or interrupted before writing.
					step.Restored = true
					if err := writeSessionManifest(path, record); err != nil {
						return fail(ExitPartialFailure, err)
					}
					continue
				}
				if step.After == "" || current != step.After {
					return fail(ExitPartialFailure, errors.New("SSH configuration changed after this session; its preimage was preserved for manual recovery"))
				}
			}
			result := ActionResult{ActionID: step.ID, Started: time.Now().UTC(), Status: "revoked"}
			e.emit(StageRevoke, step.ID, "started", "Restore the recorded session change", &report)
			if err := runner.Run(ctx, step.Rollback, io.Discard); err != nil {
				result.Status, result.Error, result.Finished = "revoke-failed", redactText(err.Error()), time.Now().UTC()
				report.Results = append(report.Results, result)
				return fail(ExitPartialFailure, errors.New(result.Error))
			}
			result.Finished = time.Now().UTC()
			report.Results = append(report.Results, result)
			step.Restored = true
			if err := writeSessionManifest(path, record); err != nil {
				return fail(ExitPartialFailure, err)
			}
		}
		record.Status = "revoked"
		record.PendingLogout = record.TailscaleJoined && options.Logout
		if err := writeSessionManifest(path, record); err != nil {
			return fail(ExitPartialFailure, err)
		}
		e.emit(StageRevoke, "", "revoked", "Session SSH and firewall changes have been removed", &report)
	}
	if record.PendingLogout && !options.DeferLogout {
		if options.Logout {
			current := e.readTransport(ctx, record.Platform)
			switch {
			case !current.Online && current.NodeID == "" && (current.State == "NeedsLogin" || current.State == "NoState"):
				// The session device already logged out.
			case current.NodeID == record.Tailscale.NodeID && current.IP == record.Tailscale.IP &&
				current.Tailnet == record.Tailscale.Tailnet && current.MagicDNSSuffix == record.Tailscale.MagicDNSSuffix:
				if err := runner.Run(ctx, []string{tailscaleExecutable(record.Platform), "logout"}, io.Discard); err != nil {
					return fail(ExitPartialFailure, errors.New("SSH was restored but the recorded Tailscale session could not log out"))
				}
			default:
				return fail(ExitPartialFailure, errors.New("SSH was restored; current Tailscale state no longer matches this session, so logout was skipped"))
			}
		}
		record.PendingLogout = false
		if err := writeSessionManifest(path, record); err != nil {
			return fail(ExitPartialFailure, err)
		}
	}
	report.PendingLogout = record.PendingLogout
	report.Success = true
	report.Finished = time.Now().UTC()
	return report, nil
}

// Remove only parsed authorized_keys records whose entire comment is the
// session marker. Preserve comments, other lines, newlines and added keys.
func removeMarkedKeyLines(data []byte, marker string) []byte {
	var output bytes.Buffer
	for rest := data; len(rest) > 0; {
		i := bytes.IndexByte(rest, '\n')
		line := rest
		if i >= 0 {
			line = rest[:i+1]
		}
		rest = rest[len(line):]
		candidate := bytes.TrimSpace(bytes.TrimPrefix(line, []byte{0xef, 0xbb, 0xbf}))
		_, comment, options, extra, err := ssh.ParseAuthorizedKey(candidate)
		if err != nil || len(options) != 0 || len(extra) != 0 || comment != marker {
			output.Write(line)
		}
	}
	return output.Bytes()
}

func removeSessionKeys(path, marker string) error {
	if !filepath.IsAbs(path) || (filepath.Base(path) != "authorized_keys" && filepath.Base(path) != "administrators_authorized_keys") {
		return errors.New("unexpected authorized_keys path in manifest")
	}
	parent := filepath.Dir(path)
	info, err := os.Lstat(parent)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !info.IsDir() {
		return errors.New("authorized_keys parent is no longer a regular directory")
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return err
	}
	defer root.Close()
	base := filepath.Base(path)
	prior, err := root.Lstat(base)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !prior.Mode().IsRegular() || prior.Size() > 4<<20 {
		return errors.New("authorized_keys is no longer a bounded regular file")
	}
	f, err := root.Open(base)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !os.SameFile(prior, info) {
		return errors.New("authorized_keys changed while opening")
	}
	previous, err := io.ReadAll(io.LimitReader(f, 4<<20+1))
	if err != nil || len(previous) > 4<<20 {
		return errors.New("authorized_keys exceeds the supported size")
	}
	next := removeMarkedKeyLines(previous, marker)
	if bytes.Equal(next, previous) {
		return nil
	}
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	tmp := fmt.Sprintf(".slp-revoke-%x", random)
	dst, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = dst.Write(next)
	if err == nil {
		err = preserveKeyPermissions(dst, prior)
	}
	if err == nil {
		err = dst.Sync()
	}
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	compare, err := root.ReadFile(base)
	current, statErr := root.Lstat(base)
	if err != nil || statErr != nil || !os.SameFile(prior, current) || !bytes.Equal(previous, compare) {
		return errors.New("authorized_keys changed during revoke; re-run to preserve the concurrent edit")
	}
	// The native Windows replacement requires our shared-read handle closed.
	if err := f.Close(); err != nil {
		return err
	}
	return replaceKeyFile(root, tmp, base)
}
