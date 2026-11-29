# Hub deployment

The Hub has two independent HTTP listeners. The default addresses are
loopback. Deploy the listeners behind separate HTTPS entry points:

| Listener | Default | External surface |
| --- | --- | --- |
| Private | `127.0.0.1:18765` | Authorized Tailnet clients, typically Tailnet HTTPS on 8443 |
| Ticket relay | `127.0.0.1:18766` | Existing Caddy HTTPS site, matching only `/t/*` |

The Caddy block in [Caddyfile.example](../deploy/hub/Caddyfile.example)
preserves the path. It overwrites the client-IP header used for rate limiting,
so an internet client cannot choose its own limiter bucket. Use
`--trust-loopback-proxy` only for a loopback proxy configured that way. Keep
Caddy access logs free of the Ticket namespace; the path contains a short-lived
redeem capability. Never put the encryption seed in an HTTP path or query.

The private listener provides the dashboard, `/healthz`, ticket creation
and cancellation, `/events`, `/sessions`, and artifact upload/download. Verify
Tailnet access controls before publishing that listener. The public listener
accepts only `POST /t/{id}/redeem` and `POST /t/{id}/prejoin-error`; it has no
logs, artifacts, health route, session list or dashboard.

## Local build and smoke

```sh
node scripts/check.mjs hub-container
```

This builds [the Dockerfile](../deploy/hub/Dockerfile) in the repository root
and uses a disposable loopback-bound container to test both faces. The
[compose example](../deploy/hub/docker-compose.yml) publishes both ports only
on host loopback and uses a private data volume. Run the compose example only
where the backing filesystem and Tailnet access are controlled by the operator.

## Storage and compatibility

The [systemd example](../deploy/hub/ssh-launchpad-hub.service) creates a
private state directory for a dynamic service user. In-memory tickets and
unused prejoin records expire automatically, and restart invalidates them.
Events are stored as JSONL; uploaded UTF-8 artifacts are stored separately.
Clients verify the receipt's byte count and SHA-256.

For a migration, leave the previous log directory in place. The optional
`--legacy-data` flag adds a read-only view if the service has read access;
all new events and artifacts still go to `--data`. Provide historical access
through a read-only copy or a narrowly scoped read-only mount. Do not change
the old service account's access to its original state.

## Upgrade an existing Tailnet log receiver

1. After code acceptance, inventory the old unit, active listeners,
   `tailscale serve status`, and the Caddy unit's actual configuration path.
   Record health for every existing HTTPS site; choose a single approved
   public Ticket domain and check for path collisions.
2. Back up the active Caddy configuration, old systemd unit and old binary in a
   timestamped directory such as `/var/backups/ssh-launchpad-hub-YYYYMMDDTHHMMSSZ/`.
   Record the old service's active/enabled states and the file checksums. Leave
   the old data directory in place.
3. Build and checksum the binary before transfer:
   ```sh
   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' \
     -o build/bin/ssh-launchpad-hub-linux-amd64 ./cmd/ssh-launchpad-hub
   ```
   Install it at the path in the sample unit, stop the old receiver, and
   start the new unit. Preserve the existing Tailnet HTTPS 8443 target at
   `http://127.0.0.1:18765`; when it already points there, leave Serve
   untouched. Confirm both actual bind addresses before changing Caddy.
4. Add only the example `/t/*` block inside the selected HTTPS site. Run
   `caddy validate --config /etc/caddy/Caddyfile --adapter caddyfile` (use the
   discovered path), then reload Caddy. Keep other routes unchanged.
5. Confirm private `/healthz`, create an encrypted synthetic ticket privately,
   redeem and decrypt it through the public origin, then POST again for 410.
   Exercise public `/sessions`, `/events` and `/artifacts` and confirm that none
   reach Hub management. POST a synthetic private event, PUT and GET an
   artifact, and compare SHA-256. Recheck all sites against the baseline.
6. If any deployment or acceptance check fails, restore the saved Caddy
   config and its permissions, validate and reload it, stop/disable the new
   Hub, start the old receiver and recheck its service and sites. Restore
   the old enabled state. Keep the backups and both data directories.
