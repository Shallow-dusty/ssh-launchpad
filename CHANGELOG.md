# Changelog

All notable changes are documented here.

## [1.0.0] - 2026-11-29

Unified release merging `Shallow-dusty/remote-onboarder` into `ssh-launchpad`.
Release evidence is recorded in `docs/records/unified-v1-release-2026-11-29.md`.

- Added dual-listener Hub (`cmd/ssh-launchpad-hub`, `internal/hub`), one-use
  E2E access codes (`internal/ticket`), private progress/artifact telemetry
  (`internal/telemetry`), manual and Tailscale OAuth2 enrollment
  (`internal/tailscaleapi`), and exact-session revoke (`revoke` +
  `SessionManifest`).
- Added Windows SCM/listener PID verification, initiating-user UAC
  authorization (`target-user-only` default), three firewall policies
  (`strict`, `scoped-assist`, `none`), macOS `sshd_config.d` drop-in with
  rollback, and SHA-256 host-key + non-ASCII `~/.ssh/config` connection handoff.
- Added pinned optional component catalog (`internal/components`), verified
  offline cache (`components list|cache`), and structured OS approval walls
  (`exit 10` / `needs_human_action`).
- Added Studio access-code review with component selection and scoped revoke,
  plus Agent CLI (`host create|wait|verify|close`, `join`, `revoke`) and stdio
  MCP server (`ssh-launchpad mcp`) with `skills/remote-assist/SKILL.md`.
- Added checksum-verifying release launchers (`install.sh`, `install.ps1`),
  Homebrew/Scoop manifests, static Linux amd64/arm64 Hub binaries, and
  multi-arch GHCR container publishing (`ghcr.io/shallow-dusty/ssh-launchpad-hub`).
- Fixed NSIS uninstaller marker-check jump (`+4` to skip `SetErrorLevel 68` and
  `Abort` when `.ssh-launchpad-install` exists), empty-chunked proxy POST
  handling on `/t/{id}/redeem`, and Windows upgrade smoke cleanup timing.

## [0.2.6] - 2026-09-05

### Code consolidation and security refresh (2026-10-08/09, candidate)

- Split frontend composition, backend I/O, wizard, transfers, advanced controls
  and feedback; split desktop/CLI Go and engine probe/action/journal files
  within their existing packages.
- Derive frontend wire models, App signatures and profile defaults from Go,
  normalize nullable input and render null no-op action lists safely.
- Add optional report `reasonCode` metadata without changing schema v1 or
  exit codes; retain Wails failure reports and use their reasons in GUI/CLI
  instead of guessing from error prose.
- Share quick/full/release check profiles between local development and CI,
  with one scanner-pin source, automatic documentation checks and non-root
  Pester reports. Packaging/publication and real-host acceptance remain separate.
- Update transitive `source-map-js` from 1.2.1 to compatible 1.2.2 for
  GHSA-68fv-2mgg-jv7q; no frontend framework migration.
- Following the refreshed security scan, require Go 1.26.9 and update x/crypto
  to v0.56.0. CI derives its SDK from the same patch-level go.mod minimum.
- Normalize offline-pack filesystem paths before .NET access and containment
  checks, including provider-qualified UNC paths and unresolved parent segments;
  traversal/rooted payload paths remain rejected.

### Field acceptance fixes (2026-09-15/16)

First real-machine round on a disposable Windows Server 2022 host; ten defects
were found and fixed (details and boundaries in `docs/records/acceptance-2026-09.md`).

- Treat a missing `sshd_config` on a freshly provisioned Windows host as an
  intermediate state (warn, use the packaged stock template) instead of a hard
  probe failure, and create `%ProgramData%\ssh` before writing it.
- Generate missing SSH host keys with SYSTEM/Administrators-only ACLs and
  SYSTEM ownership so `sshd -t` and the first service start succeed.
- Distinguish the tool's own firewall scope (`ManagedScopes`), stale managed
  rules from an earlier port (`StaleManagedRules`, disabled with rollback
  state), third-party broad rules such as Tailscale's `Tailscale-In` (warning),
  and Windows rules bound to unrelated programs/app containers/services.
- Consume rollback backup markers on success so retries no longer fail with
  "backup already exists"; report an already-absent managed rule instead of
  failing.
- Stop Windows rollbacks from exiting 1 when a cleanup path is already gone,
  which had reported completed rollbacks as `rollback-failed` and aborted the
  remaining recovery actions.
- Extend generated-command syntax coverage to every planned Windows action.
- The uninstaller reports a missing install marker with exit code 68 instead of
  0, so silent removal can distinguish a refusal from a completed uninstall.

### Wizard design and interaction (2026-09-13)

- Keep the existing three-step architecture, with a clearer home flow preview,
  current-step trail, keyboard focus retention and dark/narrow-screen refinements.
- Replace timed fake probe completion with honest pending indicators; label
  irreversible actions and expose journal recovery/report export on failures.
- Incomplete verification returns to a fresh review; successful local checks
  offer key-free connection details and explicitly require a controller test.
- Browser tests build fresh assets automatically; 23 scenarios now pass.

### Security and recovery hardening (2026-09-12)

- Fail closed on unsupported SSH `Match`, custom `ListenAddress`, included
  `Port`, recursive `Include`, and extra effective ports; changing the port
  removes prior top-level `Port` directives and Verify checks every port.
- Make firewall evidence fail closed for partial/unsupported inventories:
  Windows Any-protocol allows and default inbound policy, UFW application
  profiles and unreadable rules, firewalld services/zones/direct rules,
  runtime drift, and non-accept rich rules.
- Propagate every firewall command failure, restore only plan-owned Unix
  scopes, preserve Windows managed-rule attributes, and restore prior service
  startup/running state and authorized_keys ACLs/ownership.
- Persist in-flight action intent before the first possible side effect;
  recover failed/interrupted reversible actions, fail closed on legacy
  uncertain journals, use a bounded cancellation-independent recovery context,
  and share one mutation lock across GUI, CLI, and elevated helpers.
- Replace detached risky scheduling with a cancellable in-process delay that
  retains the mutation lock; actual completion is required. Legacy detached
  jobs need manual verification before recovery. Self-cut overrides also
  require an external verification endpoint.
- Keep failed GUI Apply reports and journals available, add digest-bound
  elevated Rollback, and treat the GUI status deadline as continued tracking
  rather than process cancellation.
- Phase SSH package repair before authentication/firewall changes and reject
  unsupported dependency download strategies instead of silently going online.
- Align release defaults, package metadata, and tag-matched notes through a
  pre-packaging gate.

### Fixed

- Windows firewall scope comparison now normalizes netmask-form scopes
  (`100.64.0.0/255.192.0.0`) to CIDR (`100.64.0.0/10`). Windows rewrites
  CIDR rules into netmask form on creation, which previously made every
  Check report drift and every Apply rebuild an already-correct rule.
- `broadFirewallScope` uses the same normalization so netmask-form Any
  rules are still detected.

### Added

- Windows OpenSSH Server self-repair: the probe now records whether the
  sshd executable actually exists on disk (antivirus quarantine can remove
  it while the service and Windows capability still report installed), and
  the planner emits a `repair-ssh-install` action that reinstalls the
  Windows capability. If the server was installed outside Windows
  capabilities, the action fails with explicit guidance instead of
  guessing. Lessons from the OneClick minimal product line.

### Fixed (2026-09-04)

- authorized_keys merge commands wrap their arrays explicitly to survive
  PowerShell 5.1 single-element pipeline unrolling.
- The Check probe models Win32-OpenSSH's `administrators_authorized_keys`
  redirection for admin-group users when `sshd -T` prints the stock
  per-user default, so stock Windows hosts stay verifiable.

## [0.2.5] - 2026-08-01

### Changed

- Rebuilt the desktop wizard around user tasks instead of engine stages:
  three steps (check, review, finish; diagnose, repair, verify in repair
  mode), a self-driving plan step that preselects the detected controller
  key and rebuilds the plan on every input change, and a network-exposure
  choice that states the consequences of each option.
- Check results list concrete issues instead of an opaque step count;
  normal "not yet configured" states use neutral info styling rather than
  warning colours, and the permanently visible unsigned-installer notice
  left danger red for a neutral note.
- Advanced settings apply live on input; the save button and the hidden
  save side effects inside Check/Plan/Export are gone.
- Restrained the visual system: 12px radii, solid surfaces, small layered
  shadows, a single type scale, solid accent buttons, and Lucide icons.
- The desktop shell no longer runs a third full Probe+Plan before
  elevation; the reviewed plan's flags route execution while the
  authoritative digest check stays inside Apply's own re-plan.

### Fixed

- Plain-card and connection-facts layouts no longer jam labels and values
  together; the test step labels the port correctly and the connection
  visual is a real status emblem.
- Plan failures render a retryable error instead of an infinite spinner;
  a failed verify no longer backfills the stale Apply report; check
  failures persist instead of vanishing as toasts.
- Elevated-job polling re-renders only on state or event changes instead
  of rebuilding the DOM twice per second.
- A rollback journal whose self-computed digest mismatches now warns and
  continues instead of hard-failing the recovery path.
- Rollback confirmation uses an in-app dialog instead of native confirm().

## [0.2.4] - 2026-07-30

### Added

- Personal cards: export a compact `.sshlaunchpad-card` on the controller
  carrying its public keys, SSH port, display labels, network mode, and an
  optional Tailscale auth key; import it on a new device to prefill the
  wizard and start with the read-only Check. Cards never contain SSH private
  keys; unknown fields written by newer versions are ignored for forward
  compatibility.
- Support `transport.authKey` in profiles for unattended Tailnet bootstrap:
  when a valid `tskey-auth-` key is present and Tailscale is not online, a
  single Apply installs (if requested), joins the tailnet, and continues with
  SSH and firewall changes. Without a key the phased setup is unchanged.
- The auth key never appears in the reviewable plan, journal, exported YAML
  profiles, or support reports; exact-key and wrapped-key redaction covers
  output and failure paths. Elevation consumes its restricted request file
  before Apply. The remaining crash-residue, argv-visibility, and irreversible
  tailnet-join trade-offs are documented in `docs/threat-model.md`.

## [0.2.3] - 2026-07-29

### Security and reliability

- Gate Tailnet setup into safe phases: install Tailscale first, require an
  online signed-in transport, and only then configure SSH or firewall access.
- Stop silently choosing the first discovered controller key; validate real
  OpenSSH public-key encoding, preserve existing authorized keys, and target
  the correct Windows standard-user or administrators key file.
- Detect and disable conflicting broad Windows inbound SSH rules before adding
  the managed restricted rule; handle all declared Linux CIDRs with exact
  rollback commands.
- Make Windows SSH configuration win before existing directives and `Match`
  blocks, with validation and immediate backup restoration on failure.
- Treat blockers, manual-only actions, journal read/setup/persistence failures,
  invalid SSH evidence, disabled or unknown firewalls, and extra firewall
  scopes as incomplete work instead of successful Apply or Verify.
- Harden CLI UAC argument quoting and cancellation classification, scheduled
  task UTF-16 encoding, report redaction, archive extraction, release-version
  paths, offline-pack symlinks, and installer directory deletion boundaries.
- Bind desktop and CLI confirmation to a canonical plan digest, then carry it
  through the shared versioned elevation protocol; changed plans are rejected.
  Pre-create privileged output files as the standard user, reject redirected
  response paths and reparse points, and preserve file ownership.
- Replace age-only CLI locking with live PID ownership and stale-lock
  recovery; validate generated PowerShell and POSIX commands with native
  parsers and ShellCheck.
- Require HTTPS for all initial and redirected downloads, hash-pin offline
  executables and execute only verified staged bytes, with no runtime plaintext
  override, and select tag-matched release notes at publish time.
- Make rollback reports truthfully nonzero on invalid journals, persist rollback
  progress for idempotency, and limit Windows uninstall to owned files in the
  fixed application directory.
- Build with Go 1.25.12, which contains the standard-library security fixes
  identified by the repository vulnerability scan.

### User experience

- Add an explicit LAN-only guided route alongside the recommended Tailscale
  route, accurate phased-plan summaries, LAN connection addresses, and
  blocker explanations.
- Keep cleared key input cleared, prevent navigation away during an active
  install, and list controller keys for explicit selection in the CLI.
- Use one generated-key filename across GUI and CLI, make LAN health counts
  independent of Tailscale, and split the frontend into focused view, browser,
  icon, mock-backend, and model modules without changing the guided flow.

## [0.2.2] - 2026-07-25

### Fixed

- Preserve quoting for elevated-helper request, response, and event paths when
  their per-user cache directory contains spaces.
- Treat only the explicit Windows `ERROR_CANCELLED` result as a cancelled UAC
  prompt. A helper launch or execution failure now remains a failed install and
  keeps its diagnostic instead of incorrectly blaming the user.

## [0.2.1] - 2026-07-25

### Fixed

- Keep empty profile collections present across the Go/Wails JSON boundary so a
  fresh computer with no local `.pub` files can continue to the recommendation
  step.
- Normalize profiles before rendering and after imports, preventing language
  changes from re-triggering a failed wizard render.
- Hide Windows child-process consoles during checks, Apply, Verify, and
  rollback while preserving captured command output and explicit UAC prompts.
- Reuse the existing per-user install directory, uninstall registration, and
  shortcuts during upgrades; running copies are blocked with a close-and-retry
  prompt instead of creating a parallel installation.

## [0.2.0] - 2026-07-19

### Added

- Beginner-first Chinese/English desktop wizard with persisted language and
  system-language detection.
- Four-step Check, Recommend, Safe Install, and Test flow with plain-language
  green/yellow/red outcomes and expandable technical details.
- Standard-user Windows launch with a request-integrity-checked UAC helper and
  progress returned to the main window.
- Public-key discovery, safe generation, import/export, controller/target role
  guidance, pairing file, and explicit host-fingerprint verification advice.
- Beginner CLI wizard, bilingual help/errors, stable JSON mode, UTF-8 console
  handling, non-interactive detection, and process lock.
- Bilingual Windows double-click launchers, macOS `.command`, Linux `.desktop`,
  offline help, and per-portable bundle checksums.
- YAML/JSON profile import/export, redacted support report, stable-channel update
  check, and local offline dependency pack commands.
- E2E coverage for first run, language persistence, profile import, UAC cancel,
  idempotent revisit, narrow layout, keyboard navigation, and package contents.

### Security and distribution

- Tailnet-only remains the recommended exposure and self-cut is blocked by
  default.
- Machine reports remain stable English JSON; shareable GUI exports are
  redacted.
- Windows desktop artifacts remain unsigned. macOS artifacts are not notarized.
- No real Apply was run on a personal workstation or remote host during release
  validation.

## [0.1.0] - 2026-07-18

### Added

- Cross-platform Check, Plan, Apply, Verify, and Rollback engine.
- JSON report and stable exit-code contract.
- Windows, Linux, macOS, and separate WSL planning.
- Optional Tailscale transport with tailnet-only default exposure.
- Self-cut detection, delayed risky actions, journals, and rollback.
- Verified resumable download core and five download strategies.
- Standalone PowerShell 5.1 and POSIX shell bootstraps.
- Accessible Wails desktop Studio.
- Multi-platform CI, browser tests, package smoke tests, checksums, and SBOM.

### Distribution notes

The first release is not code-signed or notarized. No Apply was run against a
production or personal remote-access host as part of release validation.
