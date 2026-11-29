# Network and download strategy

## Source priority

1. Existing system package manager with configured trusted repositories.
2. SSH Launchpad GitHub Release assets.
3. A user-specified HTTPS mirror.
4. A user-specified proxy transporting the same verified artifact.
5. A local offline bundle with an explicitly pinned SHA-256.
6. A previously downloaded, checksum-verified cache.

Tailscale installation follows the same principle: use a trusted system package
repository or a deliberately supplied offline installer. SSH Launchpad does not
pipe network content into a shell. Mirror/proxy/cache selection for downloading
SSH Launchpad itself belongs to the bootstrap scripts' command-line options;
they do not consume a profile's `download` fields. Those profile fields are
reserved for dependency adapters. The [component catalog](components.md)
adds trusted package-manager providers, official pinned Windows MSI and macOS
PKG artifacts, and an explicit offline directory. Unsupported combinations
fail in Plan rather than choosing an unverified download.

On Linux and WSL, `package-manager` can install Tailscale through APT,
DNF or YUM when the existing local package metadata lists a candidate. Check
and Plan do not refresh metadata or add repositories. On a systemd host,
selecting installation plans package install, `systemctl enable --now tailscaled.service`,
then sign-in (if authorized), in that order. The installed package and
service startup persist across rollback. If an existing daemon is stopped, start it and recheck its Tailnet before authorizing sign-in. Non-systemd hosts need manual setup. If the package is not
available, configure a trusted signed repository and refresh its metadata
before planning again, or install a verified offline package and start
`tailscaled` before joining. Follow the manual
instructions for your distribution in the [Tailscale Linux guide](https://tailscale.com/kb/1031/install-linux).
The Linux CLI wizard also offers an explicit LAN-only setup when Tailscale is
not online; it still requires a fresh plan and the normal firewall checks.

## Integrity and availability

- HTTPS is mandatory for network sources.
- SHA-256 is mandatory before installation or extraction. Offline executables
  are copied into privileged staging while hashing, and only those staged bytes
  are executed.
- The Go downloader supports retry with exponential backoff, `.part` files,
  HTTP range resume, and cache reuse only after validation.
- The bootstrap scripts retry and cache release assets. A hash mismatch aborts
  and leaves the artifact available for diagnosis.
- Bootstrap proxy and mirror settings are explicit command inputs; environment
  defaults are reported but not turned into trust. Profile settings are not
  implicitly forwarded to package managers.
- TLS certificate verification is never disabled.

Checksums prove that an asset matches the published manifest; they do not
replace release signing. `v0.2.0` also publishes an SBOM. Signing and
notarization status is stated in each release.
