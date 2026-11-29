# Optional components and offline cache

`check`, `plan`, and `components list` do not install anything or download
packages. The installer resolves components only while executing a confirmed
Apply. The CLI and desktop program do not bundle third-party installers.

| Component | Assist default | What it does |
| --- | --- | --- |
| `openssh` | On | Check or install OpenSSH using the platform provider |
| `tailscale` | On | Optionally install Tailscale and connect to the selected Tailnet |
| `ssh-hardening` | On | Manage SSH authentication, public keys and the service |
| `firewall` | On | Apply the selected [firewall policy](architecture.md#firewall-policy) |
| `telemetry` | On | Queue redacted events and send artifacts to the private Hub in an assist session |
| `gui` | Separate | Download SSH Launchpad Studio independently |

A profile with no `components` field uses the legacy engine selection.
An explicit array sets the selection; an empty array skips all mutations.
Disabling only SSH hardening also leaves managed access and firewall unchanged.

```sh
ssh-launchpad components list --platform windows/amd64 --json
ssh-launchpad components cache --components openssh,tailscale --platform windows/amd64 --dir ./offline-cache
ssh-launchpad plan --profile profile.yaml --offline-dir ./offline-cache
ssh-launchpad apply --profile profile.yaml --offline-dir ./offline-cache --yes --plan-digest REVIEWED_DIGEST
```

## Sources

The [embedded catalog](../internal/components/catalog.json) contains the
exact URLs, SHA-256, byte counts and publishers. Windows OpenSSH defaults to
Windows Capability. Select `download.openSshProvider: msi-official` or supply
an offline directory on a fresh Windows target to use the pinned official
Win32-OpenSSH MSI instead. An existing Capability service is repaired with
its own provider; an existing Win32-OpenSSH service uses the corresponding
MSI repair path. These are explicit alternatives, not automatic provider
crossgrades.

Official Tailscale installation uses the pinned MSI (x64/ARM64) or universal
macOS PKG. Windows can explicitly select the system package manager
(`winget`). Use an administrator-configured, trusted repository on
Linux/WSL, or install a verified offline dependency before Check. macOS
uses the built-in OpenSSH and its Remote Login service.

Each catalog artifact requires HTTPS with no redirect downgrade, the pinned
byte count and SHA-256. Apply stages new bytes in a private directory before
any installer runs. Windows additionally checks Authenticode validity and
the expected publisher organization; MSI busy status 1618 retries at most
three total attempts. Status 1641 or 3010 surfaces a restart warning. The
macOS PKG also checks its notarization and Developer ID Installer.

When a named offline file is missing, Apply can download the exact catalog
asset. A file of the wrong size or hash stops Apply with `download_failed`;
move it aside explicitly and then recache. The cache command never executes
an installer or overwrites an existing invalid file.

## Permission walls

Confirmed `apply --non-interactive` reports exit 10 and
`reasonCode: "needs_human_action"` when the operator is needed. The
`humanAction.code` identifies Windows UAC approval, Unix sudo approval,
macOS Remote Login, or macOS Tailscale VPN approval. Verify never elevates.
Run automated Plan and Apply in the same authorized administrator session and
pass the digest of that plan. Non-interactive Apply does not open an approval
prompt or switch to a more privileged plan behind the caller's back.

At a terminal, `apply --yes` without a digest first displays a read-only
plan (an administrator plan if the changes require it). Enter `?` to inspect
the full JSON, then enter the displayed digest to authorize Apply. With JSON
output, redirected input/output or `--non-interactive`, supply the digest
explicitly; there is no interactive fallback.

For macOS, use `--wait-human 5m` to wait for the Remote Login listener or the
Tailscale backend. If manual Remote Login must resume later, the existing
hardened policy and journal are retained while waiting. To back out, use
the reported journal with Rollback; don't enable Remote Login after rolling
back an incomplete setup.
