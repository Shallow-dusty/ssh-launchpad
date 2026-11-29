# Current status

Last release and CI baseline: **2026-11-29** ([v1.0.0](https://github.com/Shallow-dusty/ssh-launchpad/releases/tag/v1.0.0)).
Real-host Apply/Rollback acceptance baseline: **2026-09-16** (Windows Server 2022).
This document owns the current version, verified scope, and open boundaries.

## Release state

| Item | Recorded state |
| --- | --- |
| Published release | [v1.0.0](https://github.com/Shallow-dusty/ssh-launchpad/releases/tag/v1.0.0) (tag at `bc6df1b`, published 2026-11-29) |
| Source version | `1.0.0` (`VERSION`, Go `launchpad.Version`, `frontend/package.json`, `wails.json`, and release scripts aligned) |
| Last green CI | Main CI run [`46255416186`](https://github.com/Shallow-dusty/ssh-launchpad/actions/runs/46255416186) — 9/9 jobs passed (Linux, macOS, Windows, UI, scripts, vuln, secrets, hub-container) |
| Last green Release | Release run [`46241422772`](https://github.com/Shallow-dusty/ssh-launchpad/actions/runs/46241422772) — 12/12 jobs passed (6 CLI bundles, Windows Studio installer + `v0.2.5 → v1.0.0` upgrade smoke, Linux amd64/arm64 Hub binaries + multi-arch GHCR image, 17 release assets) |
| Real-machine acceptance | Disposable Azure Windows Server 2022 Apply/Verify/Rollback round (2026-09-15/16); live dual-listener Hub cutover verified on operator's Tailnet host (2026-11-29) |
| Legacy repository | `Shallow-dusty/remote-onboarder` merged into this repository and archived read-only on GitHub (2026-11-29) |

## What the product does

- **One-use E2E access codes & dual-listener Hub** (`cmd/ssh-launchpad-hub`, `internal/hub`, `internal/ticket`, `internal/telemetry`): private Tailnet management/logging plane + isolated public `/t/*` single-use encrypted ticket relay.
- **Agent-friendly CLI & stdio MCP** (`cmd/ssh-launchpad`, `internal/assist`, `internal/mcp`, `internal/tailscaleapi`, `skills/remote-assist/`): `host create|wait|verify|close`, `join`, `revoke`, `components list|cache`, `mcp`, supporting manual auth keys and Tailscale OAuth2 ephemeral enrollment.
- **Shared cross-platform engine** (`internal/launchpad`, `internal/elevation`, `internal/components`): Check / Plan / Apply / Verify / Revoke / Rollback for Windows, Linux, macOS, and WSL, with pinned optional components, three firewall policies (`strict` / `scoped-assist` / `none`), permission-wall exit 10 (`needs_human_action`), self-cut protection, and session revoke manifests.
- **Desktop Studio & distribution** (`app*.go`, `frontend/`, `packaging/`, `scripts/install.{sh,ps1}`): Chinese/English Wails desktop wizard with access-code review, component selection, and scoped revoke; checksum-verifying release launchers and Homebrew/Scoop manifests.

Check and Plan are read-only; Verify never elevates. The UI does not decide
safety policy or build system commands. See [architecture](docs/architecture.md)
and [platform support](docs/platform-support.md) for the execution contract.

## Verified baseline

| Area | Recorded result | Boundary |
| --- | --- | --- |
| Three-platform CI (`v1.0.0`) | Go unit/race/vet, `staticcheck`, `govulncheck`, `gosec` (high), frontend audit/typecheck/Playwright E2E, ShellCheck, Windows Pester, gitleaks, and Hub container dual-listener smoke passed (9/9 jobs) | Mocks and generated-command checks; not live OS mutation acceptance on Windows 10/11 or macOS/Linux |
| Release pipeline (`v1.0.0`) | All 6 CLI bundles, static Hub binaries, multi-arch GHCR image, Windows NSIS installer, `v0.2.5 → v1.0.0` silent upgrade/uninstall smoke, `SHA256SUMS`, SBOM, and package manifests published (12/12 jobs) | Windows installer is unsigned; macOS binaries are not notarized |
| Live dual-listener Hub (2026-11-29) | Private Tailnet `/healthz`, event ingest, and SHA-256 artifact round-trip; public `/t/*` isolation (404 on private routes), non-consuming GET 405, single-use POST 200 + replay 410 verified | Verified with synthetic controller profile; no real device enrolled during cutover |
| Real-machine Apply/Rollback (2026-09-15/16) | OpenSSH install, firewall scoping, Tailscale join, real key-only SSH login, port change, self-cut refusal, and rollback passed on disposable Windows Server 2022 | Prior `v0.2.6` baseline; new `v1.0.0` paths (F01–F05 fixes, `revoke`, macOS drop-in, Windows 10/11 GUI/UAC) still need live-host acceptance |

Dated evidence records (not duplicated here):

- [Devin host reports and post-v1.0.0 regression verification](docs/records/devin-host-regression-2026-11-29.md) — rounds 1–3, including native Ubuntu SSH/rollback and remaining acceptance items.
- [Unified v1.0.0 integration and release record, 2026-11-29](docs/records/unified-v1-release-2026-11-29.md)
- [Code consolidation and security refresh, 2026-10-09](docs/records/code-consolidation-2026-10-09.md)
- [Real-machine acceptance, 2026-09-15/16](docs/records/acceptance-2026-09.md)
- [Security and recovery audit, 2026-09-13](docs/records/audit-2026-09.md)
- [UI refinement and browser evidence, 2026-09-13](docs/records/ui-refinement-2026-09.md)

## Open validation and product limits

- **Windows 10/11 live acceptance**: unelevated Apply exit 4 (`NeedsElevation`), actual GUI/UAC click-through, WebView2-less hosts, and `v1.0.0` `join` / `revoke` remain to be verified end to end on disposable Windows 10/11 targets.
- **macOS & Linux live acceptance**: macOS Remote Login TCC wall (`needs_human_action` + `--wait-human`), `/etc/ssh/sshd_config.d/99-ssh-launchpad.conf` apply/revoke, and Linux systemd + UFW/firewalld live Apply/Revoke have fixture/mock/ShellCheck coverage, not live target acceptance.
- **Live Tailscale OAuth**: OAuth ephemeral key minting and `--delete-tailscale-device` cleanup are covered by integration-test servers; live Tailscale control-plane round-trip awaits operator OAuth credentials.
- **Firewall audit boundary**: UFW custom raw rules and independent nftables/iptables rules are outside the supported inventory. `strict` blocks on visible foreign broad rules; `scoped-assist` preserves them and reports only scoped-rule confidence.
- **Recovery boundary**: Rollback and Revoke only cover reversible or session-owned changes; installed packages or externally edited configs may require manual review.
- **Signing**: Windows artifacts are unsigned; macOS artifacts are not signed or notarized.

## Toolchain & security baseline

- Go minimum: **Go 1.26.11** (enforced in `go.mod`, CI, and `deploy/hub/Dockerfile`) with `golang.org/x/crypto` v0.56.0.
- Pinned scanners in `scripts/check.mjs`: `staticcheck@v0.7.0`, `govulncheck@v1.6.0`, `gosec@v2.28.0`.
- `GO-2026-5932` (unmaintained openpgp) remains module-only and unreachable in the production dependency graph.

## Where to go next

- **Pending work & priorities:** [ROADMAP.md](ROADMAP.md)
- **Version history:** [CHANGELOG.md](CHANGELOG.md)
- **Build/test commands & directory map:** [docs/development.md](docs/development.md)
- **Release procedure:** [docs/release-verification.md](docs/release-verification.md)
- **Full documentation index:** [docs/README.md](docs/README.md)
