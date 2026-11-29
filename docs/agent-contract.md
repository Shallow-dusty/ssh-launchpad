# Agent CLI and MCP contract

Take controller actions only for machines whose operator requested help.
Confirm mutations locally; never instruct an agent to bypass UAC, sudo
or macOS network and Remote Login approvals.

## Control side

```sh
ssh-launchpad host create --json --auth-key-file ./one-use-key.txt
ssh-launchpad host wait --session SESSION_ID --json
ssh-launchpad host verify --session SESSION_ID --identity-file ./controller-key --json
ssh-launchpad host close --session SESSION_ID --json
```

`host create` accepts `--private-hub`, `--public-hub`, `--expected-tailnet`
and `--public-key-file`, or reads them from `host.json` in the user's Go
configuration directory under `ssh-launchpad`. Unix config and auth-key
files require mode 0600; Windows uses the corresponding private file ACL.
Pass a manual key via `--auth-key-file` or `--auth-key-stdin`. A target
already on the intended Tailnet does not need a new key. Alternatively,
`--ts-oauth` issues a one-use ephemeral tagged key using
`TAILSCALE_OAUTH_CLIENT_ID`, `TAILSCALE_OAUTH_CLIENT_SECRET` and
`TAILSCALE_TAILNET`, or the config's `oauth` fields. Credentials and access
code seeds are never written to controller session files.

The success result includes `accessCode`, `sessionId`, `expiresAt`,
`dashboardUrl`, and per-platform commands. Treat the access code as a
credential. `host wait` returns the latest terminal state and connection
details. Add `--stream` for newline-delimited progress. For authenticated
prejoin errors, pass the original code via `--code-stdin`. `host verify`
makes one noninteractive OpenSSH connection with a temporary known_hosts
derived from the reported keys and recomputed fingerprints.

`host close --delete-tailscale-device` needs the same OAuth scope and a node
binding recorded by `host wait`. It selects by the session node ID,
Tailnet IP and tag. Use after the target removes local access; deleting a
node early removes its Tailnet recovery path.

## Target side

```sh
ssh-launchpad join --ticket-stdin --yes --json --non-interactive --wait-human 3m
ssh-launchpad join --resume --session SESSION_ID --yes --json --non-interactive
ssh-launchpad revoke --session SESSION_ID --yes --json --non-interactive
```

An interactive join displays the plan and asks for confirmation. For automation,
`--yes` is the explicit consent flag. `--dry-run` consumes a single-use
ticket to decrypt and preview but performs no local Apply; mint another
ticket to start a separate run. On Linux, a fresh `join --dry-run` requires an
already-authorized root process to inspect SSH and firewall policy. Otherwise
it exits before reading or redeeming the code and does not request elevation.
`join --resume --dry-run --session SESSION_ID` never needs a new code.
Before using a real code via stdin, close
the input after the single value. `--offline-dir` is a local, verified
component cache; the controller cannot select local execution paths.

For standalone Apply, interactive elevation first obtains a read-only
administrator plan. Review its actions and confirm its digest before Apply.
For automation run Plan and Apply as the same identity with the same profile;
a digest from a different privilege level is refused. If an assist session
finishes a dependency phase and reports a new plan, use
`join --resume --session SESSION_ID --dry-run` to review the current phase,
then pass its digest to `join --resume --session SESSION_ID --yes --plan-digest DIGEST`.

Reports use `schemaVersion: 1`, `success`, `exitCode`, and `reasonCode`.
The usual engine failure fields still apply. Exit 10 and
`reasonCode: "needs_human_action"` include a `humanAction` with an instruction,
poll condition where applicable, and a resume command. Ask the operator to
perform the named UI action. Resume needs no second ticket redemption and no
stored auth key. If the one-use key never reached Tailscale, sign in to the
expected Tailnet or have the controller issue a fresh ticket after ending
the previous session. If Join stops at a prerequisite before any local
session is created, resolve the reported blocker and request a fresh code.

Revoke removes marked authorized_keys records, restores owned configuration
and firewall changes and leaves later user keys alone. If the live sshd
policy changed after Apply, Revoke stops and keeps the preimage for manual
review. Tailnet logout is limited to the node joined by this session and can
be skipped with `--logout-tailscale=false`. Revoke blocks on the active SSH
path unless explicitly confirmed with an independent recovery endpoint.

## MCP (stdio)

Configure the local stdio server command `ssh-launchpad mcp`. It exposes
`host_create`, `host_wait`, `host_verify`, `host_close`, `join` and `revoke`.
Inspect the JSON Schemas with `tools/list`. Join and revoke require
`confirmed: true`; they never trigger interactive shell prompts through MCP.
Keep credential paths and live access codes outside reusable agent prompts or
logs; only the intended recipient should receive the code.

See [the engine exit code table](architecture.md#report-and-exit-contract)
and the [wire security model](ticket-protocol.md).
