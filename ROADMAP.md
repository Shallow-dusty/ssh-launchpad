# Roadmap

[Unified v1.0.0](https://github.com/Shallow-dusty/ssh-launchpad/releases/tag/v1.0.0)
is published (2026-11-29). Completed integration work belongs in
[CHANGELOG.md](CHANGELOG.md) and the dated evidence records under `docs/records/`;
this file tracks only pending post-v1.0.0 work and open acceptance items.
Current baseline: [STATUS.md](STATUS.md).

## P0 — Real-host acceptance on v1.0.0

Run against disposable targets with an independent recovery channel; never run
mutating acceptance against the development workstation or personal hosts.
Procedure reference: [the acceptance record](docs/records/acceptance-2026-09.md#next-acceptance-round).

- [ ] **Windows 10/11 end-to-end assist round:** exercise `install.ps1` and Studio
  installer, one-use access code `join` (with `scoped-assist` firewall and
  non-ASCII username `~/.ssh/config` handoff), real `host verify`, and `revoke`.
- [ ] **Unelevated Windows Apply gate:** run from a standard-user session (or
  filtered Administrator token); confirm exit 4 (`NeedsElevation`) with zero
  configuration, firewall, or service changes, plus GUI/UAC confirm & cancel
  and WebView2-less host behavior.
- [ ] **macOS live assist round:** exercise `install.sh`, `join --wait-human`
  across the Remote Login TCC & Tailscale VPN approval walls, `sshd_config.d`
  hardening, `host verify`, and `revoke`.
- [ ] **Linux live acceptance:** systemd + UFW and firewalld targets across
  Apply, Verify, repeated Apply, Rollback, and Revoke (keeping UFW custom raw
  rules explicitly out of automatic inventory).
- [ ] **Live Tailscale OAuth round-trip:** verify ephemeral tagged auth-key
  minting (`host create --ts-oauth`) and post-revoke node deletion
  (`host close --delete-tailscale-device`) against a real Tailnet OAuth client.

## P1 — Distribution & operational polish

- [ ] **Automated tap / bucket publication:** push generated `ssh-launchpad.rb`
  and `ssh-launchpad.json` from `release.yml` into dedicated Homebrew tap and
  Scoop bucket repositories so `brew install` / `scoop install` work by short
  name without downloading manifests manually.
- [ ] **Interruption stress acceptance:** kill / power-loss during Apply and
  Revoke on disposable hosts; validate write-ahead journals, `SessionManifest`,
  and recovery beyond unit fixtures.
- [ ] **Installer missing-marker live recheck:** confirm silent uninstall with
  deleted `.ssh-launchpad-install` exits 68 on Windows (the `+4` jump fix is
  covered in `v1.0.0` normal uninstall smoke and metadata tests).

## Candidate future features — not committed to a version

- Signed Windows artifacts and signed/notarized macOS desktop distribution when
  certificate infrastructure is available.
- Native Linux and macOS Studio desktop packages.
- Managed self-update channels with explicit checksum and rollback verification.
- Optional web-based controller view on the private Hub for monitoring active
  sessions and triggering read-only status checks without CLI.

Full release procedures live only in [the release checklist](docs/release-verification.md).
