---
name: remote-assist
description: Use SSH Launchpad's one-use access code, private Hub and reversible SSH setup to help a device owner who explicitly requested remote assistance.
---

# SSH Launchpad remote assist

Use only for a device whose operator requested this assistance. Read the
[agent CLI and MCP contract](../../docs/agent-contract.md) before starting.
This skill never asks an agent to change the operator's Tailnet, SSH or
firewall outside the reviewed SSH Launchpad workflow.

## 协助方 / Controller

1. Run `ssh-launchpad host create --json` with the operator's private Hub
   config and authorized key provider (`--auth-key-file`, `--auth-key-stdin`
   or `--ts-oauth`). Keep the code private; send it only to the intended
   owner through an agreed channel.
2. Use `host wait --session <id> --json` to follow this one session. If it
   reports a prejoin error, provide the original access code on stdin with
   `--code-stdin` for local decryption. Never request an access code in a log.
3. On `ready`, use `host verify --session <id> --identity-file <local-key> --json`.
   Verify and show the observed public host-key fingerprint. Never set
   StrictHostKeyChecking to no or accept a different fingerprint automatically.
4. After the target confirms Revoke, run `host close --session <id>`. Use
   `--delete-tailscale-device` only for the OAuth-enrolled session node
   and with the controller's approval.

## 被助方 / Target

1. Verify that the human recognizes the controller and intends to allow
   these SSH changes. Use an installed verified release, or the repository's
   checksummed bootstrap. Keep the code out of shared logs.
2. Run `ssh-launchpad join --ticket-stdin --yes --json --non-interactive --wait-human 3m`
   only after approval. A dry-run decrypts by consuming that code; use a
   fresh code for a separate real run.
3. For exit 10, follow the exact `humanAction.instruction`. Ask the owner
   to approve the system dialog, then run the reported resume command with
   `--yes` once approved. Do not bypass OS permissions or elevate on Verify.
4. After assistance, run `ssh-launchpad revoke --session <id> --yes --json`
   from a local or independent session. Inspect failure details and keep
   the manifest and recovery journal if a changed configuration prevents
   automatic restoration.
