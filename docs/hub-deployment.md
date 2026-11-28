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

Back up the current reverse-proxy config, old log service unit and old binary
before switching services. Use `caddy validate` on the candidate before any
reload. Accept the switch only after private health, encrypted single-use
redemption, public isolation, event/artifact SHA-256 readback, and health of
every existing site pass. On failure, restore the saved Caddy config and
reload it, stop and disable the new Hub, and start the previous service.
