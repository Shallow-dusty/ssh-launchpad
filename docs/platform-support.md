# Platform support

| Target | Portable CLI | Beginner launcher | Apply model | Desktop | v0.2.0 evidence |
| --- | --- | --- | --- | --- | --- |
| Windows 10/11 x64 | Yes | 中文/English `.cmd`; direct EXE wizard | OpenSSH Windows Capability, service, scoped firewall, on-demand UAC | Unsigned x64 installer | local build/read-only checks, mocks, Go/Pester/E2E, Windows CI |
| Windows 10/11 ARM64 | Yes | 中文/English `.cmd`; direct EXE wizard | Same generated adapter | No installer | cross-build and unit/CI package smoke |
| WSL | Yes, distinct target | terminal CLI | Linux distribution service; Windows state not conflated | No | planner/adapter tests and generated commands |
| Linux x64/ARM64 | Yes | terminal `.desktop` plus CLI wizard | common systemd distributions; sudo on demand | No native GUI package | native CI, ShellCheck, unit and package tests |
| macOS Intel/Apple Silicon | Yes | `.command` plus CLI wizard | system OpenSSH and launchd; sudo on demand | No native GUI package | native CI, unit and package tests |

PowerShell bootstrap supports Windows PowerShell 5.1 and PowerShell 7. It sets
UTF-8 only for its current process so machine-wide console configuration is not
changed. The Go CLI uses Windows Console APIs and restores prior code pages on
exit. JSON files are UTF-8 without BOM.

On Linux/macOS, `LANG`/`LC_ALL` select Chinese only for a UTF-8 Chinese locale.
A non-UTF-8 locale falls back to English/ASCII. Non-TTY/CI execution never waits
for prompts or emits animation/color; `NO_COLOR` is honored because the CLI
does not require ANSI color.

The table's evidence column records the original v0.2.0 baseline, not a new
execution of every CI/native test. Current published baseline and evidence are
tracked in [STATUS](../STATUS.md), the
[Unified v1.0.0 release record](records/unified-v1-release-2026-11-29.md), the
[September audit](records/audit-2026-09.md), and the
[real-machine acceptance record](records/acceptance-2026-09.md).

## Current native boundary

- Real Apply was not run on the development workstation or a personal remote
  host.
- Windows UAC request integrity, cancellation, progress return, and mock Apply
  are tested with mocks. One disposable Windows Server 2022 round accepted
  live Apply/Verify/Rollback and installer upgrade/uninstall on 2026-09-15/16.
  Windows 10/11 client behavior, real GUI/UAC click-through, WebView2-less
  hosts, the unelevated Apply gate and the post-round uninstall exit-code fix
  still require acceptance; see the dated record and STATUS.
- Linux/macOS adapters are exercised by native CI and generated-command tests,
  not by changing a production host. Native CI is configured; its latest remote
  run was not checked as part of local verification.
- UFW/firewalld evidence is deliberately narrow: UFW requires a readable
  verbose inventory with a deny/reject incoming default and only fully
  understood inbound rules. Strict firewalld requires one active default zone
  with a blocking target, matching runtime/permanent rule inventories, and no
  direct rules, source bindings or port forwarding. It recognizes the stock
  `allow-host-ipv6` ICMPv6 policy and the stock `ssh`, `cockpit`, and
  `dhcpv6-client` service definitions only after checking their contents. A
  service that broadly opens the requested TCP port still blocks Apply. Other
  policies, service definitions, and unsupported rich rules require manual
  review. UFW before/after raw rules and independent
  nftables/iptables rules are not read by the current adapter; such customized
  hosts require external inventory and are not fully validated targets.
- Linux/WSL custom SSH ports are checked against SELinux independently of the
  selected firewall policy. On an enforcing host, the requested TCP port must
  already be listed under `ssh_port_t`. Unreadable enforcement or port-label
  evidence blocks SSH configuration; Launchpad does not change SELinux policy.
- Source-policy inspection rejects unmodeled `Match` blocks, custom
  `ListenAddress`, included `Port` directives and recursive includes. For
  Windows, `sshd -T -C` evaluates the stock administrator redirection and
  Launchpad's literal target-user override. Custom service executable paths
  and custom `-f` configurations block Apply.
- Windows defaults to `ssh.adminAccessMode: target-user-only`. A local
  administrator uses their own authorized_keys via a managed `Match User`
  before the stock group block. `administrators-shared` takes explicit opt-in.
  The current adapter supports a locally registered profile and an unambiguous
  local login name, including non-ASCII letters.
- macOS uses the system Remote Login port 22 and an existing
  `Include /etc/ssh/sshd_config.d/*`. The managed `99-ssh-launchpad.conf`
  is restored or removed if syntax/effective policy validation fails. The
  top-level configuration stays intact. Configure network exposure
  independently. Use `profiles/macos-example.yaml` (LAN, port 22,
  `exposure.firewallPolicy: none`) as the starting point, not the generic
  port-2222 example. The profile does not limit who can reach port 22.
- `scoped-assist` works with Windows Firewall, active UFW and an active
  firewalld default zone. Its Verify result describes the scoped rule; use
  `strict` when you require audited incoming scope.
- Windows artifacts are unsigned. macOS portable artifacts are not notarized.
  If Gatekeeper blocks the Finder launcher, follow the checksum-verified
  Terminal path in [English offline help](offline-help.en.md#macos-portable-from-terminal)
  or [中文离线帮助](offline-help.zh-CN.md#macos从终端启动-portable). Leave Gatekeeper enabled.
- Linux desktop entry launch depends on the file manager honoring `Terminal=true`
  and the executable bit; the direct CLI remains the portable fallback.
