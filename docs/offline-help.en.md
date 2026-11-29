# SSH Launchpad offline help

## Simplest path

Windows desktop users should choose the installer, open it, and follow the guided UI. For servers or computers without a desktop, extract the complete portable ZIP and open `Start SSH Launchpad.cmd`.

## macOS Portable from Terminal

If Finder says `Start SSH Launchpad.command` is damaged or cannot be opened,
leave Gatekeeper and quarantine attributes unchanged. From the official GitHub
Release, download the macOS `.tar.gz` and `SHA256SUMS` **from the same tag** into
an empty folder. Open Terminal in that folder. Set `archive` to the exact file
you downloaded (`ARM64` for Apple Silicon, `x64` for Intel; adjust the version):

```sh
archive='SSH-Launchpad_1.0.0_macOS_ARM64_Portable.tar.gz'
entry=$(awk -v name="$archive" '$2 == name && NF == 2 && length($1) == 64 && $1 ~ /^[[:xdigit:]]+$/ { print; count++ } END { if (count != 1) exit 1 }' SHA256SUMS) &&
  printf '%s\n' "$entry" | shasum -a 256 -c - &&
  tar -xzf "$archive" &&
  cd "${archive%.tar.gz}" &&
  ./ssh-launchpad
```

If verification fails, stop and re-download from the official release. If
macOS blocks the verified binary itself, stop; do not bypass the OS warning.
For a CLI profile, copy `profiles/macos-example.yaml` and replace the example
key with the controller's `.pub` key. It uses LAN and Remote Login port 22
with `exposure.firewallPolicy: none`: restrict network access separately;
this profile adds no firewall rules and does not change the global defaults.

## Do not mix up the keys

- You are setting up the target computer.
- It needs the controller computer's `.pub` public key.
- The private key has no `.pub` suffix and must stay on the controller. Never copy, paste, upload, or store it in a profile.
- On the first connection, compare the host fingerprint instead of silently accepting an unknown fingerprint.

## No network

The tool runs offline. Bootstrap scripts and `install.sh` / `install.ps1` can use an explicit HTTPS mirror/proxy or a local release directory verified against `SHA256SUMS` (also published as `checksums.txt`). Profile download fields are not implicitly forwarded to dependency package managers.

When dependencies are missing, Unified v1.0 supports `ssh-launchpad components cache` to prefetch verified Windows OpenSSH/Tailscale MSIs or the macOS Tailscale PKG and reuse them with `--offline-dir`. Legacy profiles still support a SHA-256-pinned Windows Tailscale `offlineBundle`. Unsupported combinations are blocked. Never disable TLS or security software to bypass verification.

## Permission, cancellation, revoke, and recovery

Start the Windows GUI as a normal user; system changes/recovery request UAC when needed. Follow the Unix CLI's administrator guidance separately. In non-interactive mode, OS approval walls (Windows UAC, Unix sudo, or macOS Remote Login/VPN dialogs) exit with code 10 (`needs_human_action`) and explicit instructions. Cancelling permission stops further work.

After assistance ends, use "End assistance and revoke" in Studio or run `ssh-launchpad revoke --session <SESSION_ID> --yes` to remove only the session-marked public keys and managed rules. After partial failure, later steps stop and enabled auto-rollback attempts reversible recovery. The failed-Apply page and advanced settings offer report export and Recover reversible changes. Installed packages/logins may remain. Inspect recovery results before retrying; keep the window open while an operation is still active.

## Remote-session safety

If the only connection depends on SSH or Tailscale, SSH Launchpad blocks actions that could disconnect itself. Run locally on the target, prepare a second channel, or complete external verification from another computer.

`--schedule-risky` is an in-process delay retaining the mutation lock, not a detached task; keep the process running. Legacy scheduled journals require manual task verification. Custom UFW raw rules are not completely inventoried automatically.

A successful finish means local checks passed. Still test public-key authentication from the controller and compare the host fingerprint.

This version is not code-signed. When the operating system warns, verify the Release SHA-256 first; disabling SmartScreen or security software is not recommended.
