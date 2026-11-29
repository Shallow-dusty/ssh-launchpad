# Development

Requirements: Go 1.26.11+ (the security minimum in `go.mod`), Node 22+ (CI uses 24), the pnpm version pinned in `frontend/package.json`, and installed
Playwright Chromium. Full checks also require **ShellCheck 0.11.0 or newer**
on Unix or Pester 5.7.1+ with PowerShell 7 on Windows. Check `shellcheck --version`:
distribution packages on some Linux LTS releases ship 0.8 or 0.10, which fail
the generated-command checks. Use a current package or a verified upstream
binary on your user `PATH`. On Linux x86_64 or arm64, the same checksum-pinned helper used by CI is available locally: run `tool_dir=$(sh scripts/internal/linux-shellcheck.sh)` and, after it succeeds, `export PATH="$tool_dir:$PATH"`. Wails 2.13/NSIS are needed only for
native desktop/installer builds. Windows-generated script syntax uses
Windows PowerShell 5.1 in the native Go suite; when `pwsh` is available on
Unix the same generated scripts also receive a parser-only check there.

```text
cd frontend
pnpm install --frozen-lockfile
pnpm exec playwright install chromium
cd ..
node scripts/check.mjs quick
node scripts/check.mjs full
# Full checks plus the pinned Go security scanners:
node scripts/check.mjs release
```

Use a Corepack pnpm shim or install the exact version from `frontend/package.json`
and run frontend commands from `frontend/` so the pin is picked up. CI and
release read the same pin. Run the freshly checked CLI from `build/cli/` (the Hub is there too). Wails owns `build/bin/` and may clean it; binaries left there by older CLI builds are stale.

The same runner is used by CI and release workflows. Every workflow Go setup
reads `go.mod`, not a separate version pin; its patch-level `go` directive
also enforces the security minimum for local builds. `quick` covers Go
unit/vet/CLI build, generated types and documentation; `full` adds race tests,
frontend dependency audit/build/browser tests and platform script checks.
`release` adds staticcheck, govulncheck and gosec. The scanner subprocesses select the exact Go patch from `go.mod` so their export-data reader matches the compiler, even with a newer host Go. None of these commands runs
live Apply, installer lifecycle acceptance, tagging or publication.

Individual groups: `go`, `race`, `types`, `ui`, `docs`, `scripts`, `vuln`,
`security`, `hub-container`. The Go groups test, build and scan both CLI and
Hub code; the separate Docker group needs a Linux container runtime and checks
the two listener boundaries. Scanner pins live only in `scripts/check.mjs`; failing groups stop
the run. Gosec excludes ignored/generated `build/` artifacts, not source
packages; all production packages and maintained Go tools stay in scope. `ui` builds once, via the existing `test:e2e` script.

Build the versioned per-user Windows upgrade installer through the project
wrapper so the custom NSIS identity/upgrade checks and GUI version resources
are applied:

```text
pwsh -NoProfile -File scripts/build-windows-installer.ps1 -Version 1.0.0
```

On Windows, `node scripts/check.mjs scripts` invokes
`scripts/check-pester.ps1` in a child PowerShell process. Its XML output stays
in `build/audit/pester/testResults.xml`; a failed suite propagates to the
runner instead of being hidden by a later successful command.

Serialize Go test packages with `-p 1`: separate test binaries exercise the
same system-wide mutation lock. Package-local race detection and intentional
lock-contention tests remain enabled. Do not run another mutation test suite
or a real Apply concurrently.

Never run tests that change SSH, Tailscale, RDP, or firewall state on a real
host; cover those paths with mocks, command parsers, and generated-command
tests. When touching recovery, also exercise failure before, during, and after
the first mutation plus cancellation and repeated Rollback.

Local full-package assembly is provided by `scripts/package-release.ps1`; the
release workflow performs the equivalent isolated packaging jobs in CI and
runs the Windows installer/upgrade smoke on a Windows runner. Portable
artifacts contain compiled binaries and do not require this development
toolchain. A release tag must have a matching `.github/release-notes-<tag>.md`;
publishing deliberately fails when the file is absent.

## Repository map

| Path | Responsibility |
| --- | --- |
| Root `main.go`, `app*.go`, `elevation.go`, `rollback.go` and adjacent tests | Wails desktop entry and Go bridge (`app_access.go` owns access-code/component/revoke flows); kept at the root for the existing build contract |
| `cmd/ssh-launchpad/` | CLI wizard, machine JSON entry, `host`/`join`/`revoke`/`components`/`mcp` subcommands, terminal and process handling |
| `cmd/ssh-launchpad-hub/`, `deploy/hub/` | Dual-listener Hub binary, Dockerfile, systemd unit, and Caddy `/t/*` proxy examples |
| `internal/hub/`, `internal/ticket/`, `internal/relay/` | Private events/artifacts and the isolated E2E encrypted ticket protocol |
| `internal/assist/`, `internal/tailscaleapi/`, `internal/mcp/` | Controller/target assist workflows, manual/OAuth Tailscale key & device management, and stdio MCP server |
| `internal/components/`, `internal/verifieddownload/` | Pinned component catalog (`catalog.json`), HTTPS+SHA-256 downloader, and offline cache |
| `internal/telemetry/` | Local telemetry spool, HTTPS replay, verified artifact uploads, and feedback ZIP export |
| `internal/launchpad/` | Shared planner/executor, probes, platform actions, `needs_human_action`, recovery journals, and session revoke manifests |
| `internal/elevation/` | Shared GUI/CLI elevation request protocol and file permissions |
| `frontend/src/`, `frontend/tests/` | TypeScript/CSS Studio wizard (`access.ts` owns access-code UI) and Playwright browser scenarios |
| `scripts/`, `scripts/internal/` | Checksummed release launchers (`install.sh`, `install.ps1`), build, manifest rendering, packaging, and offline-pack tooling |
| `packaging/` | Source-controlled launcher, NSIS installer, Homebrew, and Scoop templates |
| `skills/` | Reusable Agent skill packs (`skills/remote-assist/SKILL.md`) |
| `profiles/` | Sanitized example profiles only, never real device profiles |
| `tests/` | PowerShell/Pester, install-script, manifest, and release-package smoke tests |
| `.github/` | CI/release workflows and tag-matched release notes |
| `docs/` | Current topic guides and navigation |
| `docs/records/` | Dated audit, UI, acceptance, consolidation, and release evidence summaries |
| `docs/90.Archive/` | Superseded documents/screenshots/handbooks, with an ARCHIVE_NOTE per entry |

### Source responsibilities

Frontend modules keep the existing vanilla TypeScript UI and a single shared
state, without a framework migration:

| Module | Responsibility |
| --- | --- |
| `frontend/src/main.ts` | Composition, application shell, rendering and DOM event wiring |
| `state.ts`, `profile.ts` | State construction, shared defaults and profile normalization |
| `backend.ts` | The sole Wails App access point; binds desktop or preview at startup, owns file-dialog/download and mock differences |
| `wizard.ts` | Check/review/install/verify transitions, key-input debounce, job polling and recovery |
| `access.ts` | One-use access-code review, optional component selection, and scoped session revoke UI |
| `transfers.ts` | Public-key/profile/card workflows and browser file parsing |
| `advanced.ts` | Live advanced settings, report export and update feedback |
| `feedback.ts` | Dialogs, toast/announcements, error presentation and clipboard handoff |
| `controller-context.ts` | Explicit shared collaborators passed to controllers; no service container or hidden global lookup |
| `views.ts` | Existing HTML renderers/display models; null Go action lists are treated as empty, without layout changes |

### Go/TypeScript wire contract

`scripts/internal/bridge-types` derives JSON-tagged models, enum values, App
method signatures and default profile values from Go. `pnpm run dev`,
`typecheck`, and `build` generate `build/contracts/wire-types.ts` first; this
ignored build artifact is never hand-edited or committed. No generator
framework or new package dependency is introduced.

`frontend/src/types.ts` contains only UI refinements: normalized non-null
profile arrays/maps, form strings and the user-facing stage subset. Models
and Wails signatures are no longer duplicated there. Mock reports include
the same wire metadata; the adapter normalizes Go's nullable profile values.
The Vite dev server permits only frontend files and the contracts directory,
not sibling raw audit/test artifacts.

Desktop Go methods remain on the same `App` type: `app.go` owns engine entry
points, `app_jobs.go` job lifecycle, `app_keys.go` controller-key operations,
and `app_exports.go` profile/card/report I/O. CLI dispatch remains in `main.go`,
with its wizard, key operations, output and language helpers in adjacent files.

Inside `internal/launchpad`, `probe.go` coordinates checks; `ssh_probe.go` and
`firewall_probe*.go` own detailed evidence. `planner.go` retains decision policy;
`install_actions.go`, `service_actions.go`, and the existing config/key/firewall
action files construct commands. `executor.go` owns execution/recovery and
`journal.go` journal persistence. These are file boundaries, not new Go packages:
command construction stays available across platforms for generated-command tests.

Tests stay beside Go code when package access is needed. Do not move root Go
files or `frontend/dist` just to make the directory tree more uniform: the
Wails entry embeds `frontend/dist`, and build/packaging commands rely on these
paths. `build/appicon.png` is tracked source, not disposable output.

## Generated and local-only files

| Path | Contents |
| --- | --- |
| `build/bin/`, `build/windows/`, `build/tools/`, `build/test-tmp/` | Build outputs, generated installer files, tools and test scratch data |
| `build/audit/`, `build/cloud/` | Local raw logs, repro fixtures, deployment proofs and disposable-host evidence; ignored by repository rules |
| `build/contracts/` | Go-derived TypeScript wire shapes, bridge signatures and defaults; generated before frontend checks |
| `dist/` | Local assembled release packages |
| `frontend/dist/` | Built UI embedded by Wails; only `.gitkeep` is tracked |
| `frontend/node_modules/`, `frontend/wailsjs/`, `frontend/package.json.md5` | Dependencies, generated bridge bindings and Wails bookkeeping |
| `frontend/test-results/`, `frontend/playwright-report/` | Browser test output and captures |
| `.pi/` | Harness-owned local state; ignored, not project documentation |

Do not clear old acceptance evidence as routine build cleanup. Date and scope
reports so they cannot be mistaken for a current run. Never commit raw host
identities, credentials, exported logs, or journals; commit only sanitized
evidence summaries in `docs/records/`.
