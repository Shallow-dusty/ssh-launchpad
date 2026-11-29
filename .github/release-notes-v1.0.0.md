# SSH Launchpad Unified v1.0

- One-use, end-to-end encrypted assist codes with a dual-listener Hub.
- Windows, macOS and Linux CLI, Windows x64 Studio, and a self-hosted Linux Hub.
- A pinned component catalog, verified offline packages, public-key SSH,
  scoped firewall policies and local consent before Apply.
- Private progress and checksummed artifacts, session revoke and optional
  OAuth-enrolled Tailscale device cleanup.
- `SHA256SUMS` covers the portable bundles, Windows installer, Hub binaries,
  install scripts and package-manager manifests.

The Windows installer is unsigned. Use the published checksum manifest and
review the [deployment instructions](https://github.com/Shallow-dusty/ssh-launchpad/blob/main/docs/hub-deployment.md)
before exposing a Hub. The public listener is for encrypted tickets only.
