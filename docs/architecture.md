# Architecture

## One engine, three surfaces

```text
profile.yaml
    |
    v
probe -> snapshot -> planner -> immutable action plan
                                  |
                    +-------------+-------------+
                    |                           |
                executor                    report
          journal / rollback / events       JSON v1
                    |
       +------------+------------+
       |                         |
      CLI                    Wails Studio

standalone bootstrap scripts -> verified release artifact -> CLI or Studio
```

`internal/launchpad` owns profiles, probing, planning, execution, download
verification, journals, events, and reports. `cmd/ssh-launchpad` and the
root `app*.go` bridge files only translate user input into engine calls.
The frontend binds one desktop/preview adapter in `backend.ts`; task
controllers receive shared state and UI callbacks explicitly. File/module
responsibilities are mapped in [development](development.md#source-responsibilities).
The Go package boundaries and Wails method names are unchanged. The UI does not assemble shell
commands or decide safety policy. The desktop shell passes the reviewed plan's
no-change and elevation flags as execution-path hints; the authoritative plan
digest check always happens inside the engine's own re-plan in Apply, so a
stale hint fails closed.

Secrets follow the same immutability rule. When a profile carries a
`transport.authKey`, the planner emits a marker command instead of the real
argv, so the reviewable plan and the journal never contain the key; the
executor materializes the marker into the real `tailscale up` command only
inside Apply. The plan digest still binds the key because the digest covers
the whole profile. When Windows UAC or CLI elevation is required, the
credential crosses the privilege boundary in the integrity-checked,
current-user-only request file. The helper consumes and deletes that file
before Apply; cancellation and normal parent cleanup also remove it.

`internal/elevation` owns the single versioned GUI/CLI privilege boundary.
The standard-user process writes and hashes an immutable request and
pre-creates fixed response/event files. The elevated helper verifies the
digest and same-directory paths, consumes the request, refuses reparse-point
output targets, and writes only those existing files.

## Platform boundaries

Windows uses PowerShell and Windows service/firewall providers. Linux uses
package-manager detection, systemd, sshd drop-ins, and firewalld/ufw adapters.
macOS uses system SSH, `launchd`, and platform configuration checks. A WSL
instance is a Linux target with an explicit WSL platform identity; Windows
service and firewall state is never inferred from it.

The planner produces inspectable commands, risk, elevation, reversibility, and
self-cut metadata. A canonical SHA-256 digest binds confirmation to the reviewed
profile and executable plan; Apply aborts if a fresh Plan differs. A system
mutation lock is held across that final re-plan and all Apply/Rollback work, so
desktop, CLI, and elevated helpers cannot interleave changes. On Linux and
WSL, only root can acquire the lock, at `/run/ssh-launchpad-mutation.lock`.
An invalid lock path stops mutation with a setup error, not a busy report.
The new lock does not coordinate with older releases using `/tmp`; stop any
older mutation before switching versions. The executor
refuses unconfirmed work and writes a journaled record of intended actions,
including the in-flight action before its first possible side effect, plus
completed and rollback actions. The journal carries a self-computed digest that
flags accidental corruption at rollback time; a mismatch downgrades to a
warning rather than blocking recovery. Elevated rollback additionally binds
the exact reviewed journal bytes in the elevation request. Platform commands
are intentionally declarative so unit tests can
validate them on any CI runner. Windows-generated commands are
parsed by PowerShell; Unix-generated commands are checked by `sh -n` and
ShellCheck on native CI.

## Delayed actions and recovery

`--schedule-risky` now means a cancellable in-process delay with the mutation
lock retained, not a detached scheduler job. Keep the process running. The
actual action must finish before Apply records `completed`; a successful
scheduler registration is never treated as an applied system change. Both an
explicit self-cut override and delayed self-cut work require a reachable
external verification endpoint. This preflight is TCP evidence, not proof that
the endpoint is an independent recovery channel; the operator must provide one.

On Linux and WSL, Check/Plan and Revoke use SSH environment markers and
process ancestry, so ordinary `sudo` environment reset does not hide an SSH
session. If ancestry is unreadable and sudo markers remain, the engine treats
the session as SSH for safety.

Old journals with detached `scheduled` actions cannot be automatically recovered
safely: stop/verify the old task externally and review its backups manually.
New write-ahead journals include the in-flight action in recovery. Irreversible
interrupted work stays an incomplete recovery, never a successful full restore.

## Report and exit contract

Every stage produces a schema-version-1 report. In a terminal `check` shows a localized inventory; use `--json` or `--output -` for the full report. Piped and non-interactive output stays JSON. Only Verify reports connection readiness. Failed reports may include the
additive `reasonCode` diagnostic; existing fields and process exit codes stay
stable. In particular, `confirmation_required`, `plan_changed` and
`mutation_busy` share exit 5 but are distinct causes. GUI and CLI use this
metadata rather than classifying English error words.

The Wails Run method retains expected engine failures as reports, instead of
rejecting a promise and dropping the diagnostic payload. The frontend adapter
wraps failed stages in a report-bearing error; Verify drift with a remaining
plan stays an inspectable result, never a successful Apply-time substitute.
Unknown file/runtime failures retain their raw detail. Exit codes are stable:

| Code | Meaning |
| ---: | --- |
| 0 | success |
| 2 | invalid profile |
| 3 | verification failed |
| 4 | elevation required |
| 5 | confirmation required |
| 6 | self-cut blocked |
| 7 | partial failure |
| 8 | download failure |
| 9 | unsupported platform or capability |
| 10 | operator action required (`needs_human_action` and structured `humanAction`) |

Reports keep network reachability, service health, effective authentication,
configuration validity, authorized-key evidence, and firewall confidence as
separate fields. Windows validates the executable and config from the SCM
service registration, and Verify requires the requested listening sockets
to belong to that service PID. UAC applies to the persisted initiating SID;
the helper resolves its local account name and home using Windows.

A successful SSH Verify includes `connection`: address, port, target user,
OpenSSH configuration and SHA-256 host fingerprints from the effective
`sshd -T` HostKey files' public companions. Non-ASCII users get an ASCII
alias plus a `User` directive instead of a shell `ssh -l` invocation. Support
exports omit these device-specific connection details.

### Firewall policy

- `strict` (default): requires the supported incoming-blocking firewall
  profiles and complete SSH port/scope evidence. Only identified local legacy
  OpenSSH rules and Launchpad's own rules are changed automatically on
  Windows. Foreign broad rules block Apply. Verify: `strict_scoped`.
- `scoped-assist`: uses Tailnet or explicit CIDRs. It preserves third-party
  and GPO rules and verifies only the scoped rule. Optional Windows inbound
  allow inventory is collected concurrently with a bounded budget and stays
  outside the plan digest. Verify: `scoped_rule_only_foreign_preserved`.
- `none` (also legacy `exposure.mode: none`): leaves the firewall untouched and
  still requires public-key-only SSH. Verify: `unmanaged_by_request`.

See [platform support](platform-support.md) for provider-specific boundaries.
