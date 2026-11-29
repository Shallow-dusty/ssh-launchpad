# E2E access ticket protocol

The controller generates a 96-bit random ticket ID and a separate 128-bit
secret seed. The access code is either
`SLP1.<id>.<base32-seed>` or `slp://assist.example.test/t/<id>#<base32-seed>`.
The seed is retained by the endpoints, never sent in HTTP paths, query
parameters, body or headers. Redeem identifiers are short-lived bearer
capabilities; disable access logging for `/t/*` on the public proxy.
An access code can be sent through stdin to keep it out of process arguments.

The controller derives 32 key bytes with HKDF-SHA256 using
`slp-ticket-v1:<id>` as info. It encrypts JSON v1 using AES-256-GCM, a fresh
12-byte random nonce and the same string as AAD. The private
`POST /api/v1/tickets` receives only the ticket ID, opaque ciphertext and
nonce, session ID, TTL seconds, and optional SHA-256 of a random prejoin token.
The TTL defaults to 30 minutes and may be 5 minutes to 24 hours.

The public listener only accepts these actions:

- `POST /t/<id>/redeem`, no body. The Hub removes the stored ciphertext
  under its mutex before sending it. A second request sees 410 (or 404
  after expiry or restart). GET receives 405 and leaves the ticket intact.
- `POST /t/<id>/prejoin-error`, a token checked against its pinned hash plus
  an encrypted error summary. The summary is capped at 32 KiB and uses a
  separate GCM key and AAD derived with `slp-prejoin-error-v1:<id>`. Only a
  redeemed, unexpired ticket with a matching token can submit one summary.
  The controller fetches it through the private session wait API.

The public handler does not mount private routes and applies per-client
rate limiting. The Hub holds ticket ciphertext and temporary metadata in
bounded memory. Ticket state and unread ciphertext are lost on restart.
If the first redeem response is lost, issue a new code; the old one has
already been consumed.

The deployment and reverse-proxy boundaries are documented in
[Hub deployment](hub-deployment.md).
