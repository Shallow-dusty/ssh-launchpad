# Troubleshooting and recovery

## Read the layers in order

1. `check`: is the client/server installed and which target is being inspected?
2. `plan`: which exact service, configuration, key, firewall, or transport
   action differs?
3. `verify`: is config syntax valid, is the service running, is the expected
   port listening, is its firewall scope correct, and can the protocol be
   reached?
4. From a separate controller, test KEX and then authentication. Do not infer
   key acceptance from TCP reachability.

## Linux: `sudo: ssh-launchpad: command not found`

`sudo` may use a restricted `secure_path`, especially on RHEL-family systems;
`/usr/local/bin` can be absent even when the command works as your user. If a
step requires elevation, use the absolute path to a checksum-verified,
admin-installed binary in a root-owned directory, for example
`sudo /usr/local/bin/ssh-launchpad version`. Substitute the actual trusted
install path. Do not change `sudoers`, forward your user `PATH`, or run a
binary from a user-writable directory as root to work around this. Run
read-only commands without elevation unless the diagnostic explicitly requires
administrator access; Verify never requests elevation.

## Apply stopped before changing anything

Exit 4 means elevation is required. Exit 5 means confirmation or the reviewed
`plan.digest` is missing/stale, or another mutation holds the system lock; inspect
the error, wait for the active run, then run Plan again and review it. Exit 6 means an
action could interrupt the active control channel. Exit 10 (`needs_human_action`)
means an OS approval dialog or manual toggle is required (Windows UAC in
non-interactive mode, Unix sudo without passwordless access, macOS Remote Login
TCC toggle, or macOS Tailscale VPN approval); follow `humanAction.instruction`
and run the reported resume command (or pass `--wait-human 3m`). Review the JSON
plan rather than bypassing the gate.

In a container or PID namespace, sudo may hide SSH environment variables
while the namespace hides the login process. When the parent chain ends
before PID 1, Launchpad treats that session as SSH. Use a verified local
console or an independent control path rather than disabling the guard.

For a self-cut plan, establish a second control path first. Then use a delayed
action with a controller-visible `host:port` external verification target. Do
not restart Tailscale or SSH from the only session carried by that component.
`--schedule-risky` retains the lock during an in-process cancellable delay;
keep the process running. Even an explicit risk override needs an external
endpoint. TCP reachability alone does not establish an independent channel.

## Ending an assist session (`revoke`)

After assistance completes, remove session-scoped access from a local or
independent session:

```text
ssh-launchpad revoke --session <SESSION_ID> --yes --json
```

`revoke` removes only `# ssh-launchpad:<SESSION_ID>` authorized_keys entries,
restores managed firewall rules and macOS/Linux drop-ins recorded in the
session manifest, and leaves later user keys intact. If the live sshd policy
was modified externally after Apply, `revoke` stops and preserves the preimage
for manual review. Pass `--logout-tailscale=false` to stay on the Tailnet.
Once target-side revoke finishes, run `ssh-launchpad host close --session <SESSION_ID>`
on the controller (adding `--delete-tailscale-device` only for OAuth-enrolled
ephemeral nodes).

## Partial failure

The report contains `journalPath` and per-action results. On Linux, a root Apply defaults to `/var/lib/ssh-launchpad/journals/`, rather than creating root-owned artifacts in the working directory. An explicit `--journal-dir` or `advanced.stateDir` overrides that default; earlier journals remain at their reported locations. If auto-rollback did
not finish, run:

```text
ssh-launchpad rollback --journal <journal.json> --output rollback.json
```

Inspect the rollback report from a local console or an independent channel.
Rollback can only restore actions marked reversible; package installation and
external policy may require manual repair. GUI failed-Apply pages also offer
Recover reversible changes and redacted-report export. A failed recovery is not
permission to repeat the previous Apply without a fresh Check/Plan.

Legacy journals containing detached scheduled work need manual verification of
that task before restoring files. Interrupted irreversible actions remain
incomplete recovery. Do not remove journals to suppress these warnings.

## Supported-policy blockers

- Multiple shared/per-user Windows `AuthorizedKeysFile` paths or an external `AuthorizedKeysCommand` can authorize keys outside the managed file. Plans stop before modifying this policy. Ask the administrator who owns those key sources to review them; do not remove an active authentication path to make a plan pass.
- Custom SSH Match/ListenAddress, included Port or recursive Include: inspect
  existing policy manually instead of deleting it just to satisfy the wizard.
- UFW: if installed but inactive, strict mode blocks Apply. If UFW is the
  intended firewall, review its rules and your current access path before
  enabling it. Custom before/after raw rules or independent nftables/iptables
  rules are not fully inventoried and need external review.
- firewalld: the plan identifies the unsupported inventory, drift, or stock
  service that broadly opens the requested TCP port. Reconcile it separately
  and preserve your working access path; Launchpad does not remove stock
  services to make strict mode pass.
- SELinux: on an enforcing Linux/WSL host, check `semanage port -l` for the
  requested TCP port under `ssh_port_t`. If the port is missing or the evidence
  cannot be read, ask the policy administrator to review it or select an
  approved port, then run Check again. Do not disable SELinux to pass the check.
- Missing OpenSSH repair is phased: complete installation, then run a fresh
  Check/Plan. An incomplete Verify offers Review remaining changes.
- A long-running helper is not cancelled by a frontend status deadline. Keep
  tracking its terminal report and do not start another installation.

## Download failure

- Confirm the release tag and asset name.
- Confirm `checksums.txt` is next to an offline asset.
- Treat a hash mismatch as a security or cache-corruption event.
- Use an explicit HTTPS mirror or proxy; never disable certificate checking.
- Preserve the failed `.part` file if diagnosing resume behavior.
