# Unified v1.0.0 integration and release record — 2026-11-29

> Dated release evidence, not a rolling status page. See [STATUS](../../STATUS.md)
> for the current baseline and [ROADMAP](../../ROADMAP.md) for pending work.

## Scope

Merged the operational lessons and Hub/telemetry capabilities of
`Shallow-dusty/remote-onboarder` (now archived on GitHub) into
`Shallow-dusty/ssh-launchpad`, culminating in published release
[v1.0.0](https://github.com/Shallow-dusty/ssh-launchpad/releases/tag/v1.0.0).

## Published release evidence

| Gate | Reference | Result |
| --- | --- | --- |
| Integration PR | `Shallow-dusty/ssh-launchpad#5` (`a3a873f`) | Merged after 9/9 CI jobs passed |
| Post-merge release fixes | `0eddbed`, `0041d39`, `1c82100`, `bc6df1b` | Fixed NSIS uninstall jump (`+4`), upgrade smoke cleanup timing, buildx artifact filtering, and flattened bootstrap scripts |
| Release tag & commit | `v1.0.0` at `bc6df1b` | Published 2026-11-29 |
| Main CI matrix | Run `46241414427` (Linux, macOS, Windows, UI, scripts, vuln, secrets, hub-container) | 9/9 jobs passed |
| Release workflow | Run `46241422772` (quality, 6 CLI bundles, Windows Studio installer + v0.2.5 → v1.0.0 upgrade smoke, Hub Linux amd64/arm64 + multi-arch GHCR image, publish) | 12/12 jobs passed |
| Published assets | 17 assets + `ghcr.io/shallow-dusty/ssh-launchpad-hub:v1.0.0` | `SHA256SUMS`, `checksums.txt`, `ssh-launchpad.spdx.json`, `install.sh`, `install.ps1`, Homebrew/Scoop manifests verified |

## Self-hosted Hub cutover (sanitized summary)

- Deployed the static Linux amd64 `ssh-launchpad-hub` binary on the operator's
  private Tailnet host with separate loopback listeners: private management on
  Tailnet HTTPS and a dedicated public reverse-proxy route matching only `/t/*`.
- Verified before cutover completion:
  - Private `/healthz` returned HTTP 200;
  - Public origin returned HTTP 404 for `/healthz`, `/sessions`, `/events`,
    `/artifacts`, and dashboard routes;
  - Public Ticket `GET` returned 405 without consumption; first `POST`
    returned 200 and decrypted to the synthetic profile; second `POST` returned
    410;
  - Private event ingest and artifact PUT/GET matched SHA-256;
  - Pre-existing HTTPS sites on the host kept HTTP 200.
- Raw deployment proofs, checksums, and rollback metadata remain in the
  ignored local `build/cloud/` directory and are not committed.

## Remaining boundaries after v1.0.0

- No live `apply`/`revoke` acceptance was executed on a fresh Windows 10/11
  client or macOS/Linux production target during the v1.0.0 release round
  (the Windows Server 2022 live round remains dated 2026-09-15/16).
- The unelevated Windows Apply exit-4 gate, real GUI UAC click-through, and
  live Tailscale OAuth device enrollment/deletion remain to be verified on
  disposable targets.
- Windows artifacts remain unsigned and macOS artifacts are not notarized.
