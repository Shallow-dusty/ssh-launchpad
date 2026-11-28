import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { createCipheriv, createDecipheriv, createHash, hkdfSync, randomBytes } from "node:crypto";
import { setTimeout as delay } from "node:timers/promises";

const ports = [18765, 18766];
const tag = "ssh-launchpad-hub-smoke-" + process.pid + "-" + randomBytes(4).toString("hex");

function docker(args, capture = false) {
  const result = spawnSync("docker", args, { encoding: "utf8", stdio: capture ? "pipe" : "inherit" });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error("docker " + args[0] + " failed (" + result.status + ")");
  return result.stdout?.trim() ?? "";
}

function allowedLoopback(raw) {
  const origin = new URL(raw);
  if (origin.protocol !== "http:" || origin.hostname !== "127.0.0.1" ||
      !origin.port || origin.pathname !== "/" || origin.search || origin.hash ||
      origin.username || origin.password) {
    throw new Error("container smoke accepts only two disposable HTTP loopback origins");
  }
  return origin.origin;
}

function smokeTicket() {
  const alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ";
  const input = randomBytes(12);
  let pending = 0, bits = 0, id = "";
  for (const byte of input) {
    pending = (pending << 8) | byte;
    bits += 8;
    while (bits >= 5) id += alphabet[(pending >>> (bits -= 5)) & 31];
  }
  if (bits) id += alphabet[(pending << (5 - bits)) & 31];
  const aad = Buffer.from("slp-ticket-v1:" + id);
  const key = hkdfSync("sha256", randomBytes(16), Buffer.alloc(0), aad, 32);
  const nonce = randomBytes(12);
  const plaintext = JSON.stringify({ session: "synthetic container smoke" });
  const cipher = createCipheriv("aes-256-gcm", key, nonce);
  cipher.setAAD(aad);
  const ciphertext = Buffer.concat([cipher.update(plaintext), cipher.final(), cipher.getAuthTag()]);
  return {
    id,
    envelope: { nonce: nonce.toString("base64"), ciphertext: ciphertext.toString("base64") },
    check(received) {
      const receivedNonce = Buffer.from(received.nonce, "base64");
      const data = Buffer.from(received.ciphertext, "base64");
      const decipher = createDecipheriv("aes-256-gcm", key, receivedNonce);
      decipher.setAAD(aad);
      decipher.setAuthTag(data.subarray(-16));
      assert.equal(Buffer.concat([decipher.update(data.subarray(0, -16)), decipher.final()]).toString(), plaintext);
    }
  };
}

async function smoke(management, relay) {
  management = allowedLoopback(management);
  relay = allowedLoopback(relay);
  if (management === relay) throw new Error("smoke requires two independent listeners");
  const req = async (base, path, method, body, status) => {
    const response = await fetch(base + path, {
      method, body, redirect: "manual", signal: AbortSignal.timeout(2_000)
    });
    assert.equal(response.status, status, method + " " + path.replace(/\/t\/[^/]+/, "/t/<ticket>"));
    assert.equal(response.headers.get("cache-control"), "no-store");
    return response;
  };
  let lastError;
  for (let attempt = 0; attempt < 45; attempt++) {
    try {
      assert.equal((await (await req(management, "/healthz", "GET", undefined, 200)).json()).ok, true);
      lastError = undefined;
      break;
    } catch (error) {
      lastError = error;
      await delay(500);
    }
  }
  if (lastError) throw lastError;

  const test = smokeTicket();
  const session = "container-smoke-" + randomBytes(4).toString("hex");
  const created = await req(management, "/api/v1/tickets", "POST",
    JSON.stringify({ ticketId: test.id, sessionId: session, ttlSeconds: 300, ...test.envelope }), 201);
  assert.equal((await created.json()).ticketId, test.id);
  const route = "/t/" + test.id + "/redeem";
  await req(relay, route, "GET", undefined, 405);
  test.check(await (await req(relay, route, "POST", undefined, 200)).json());
  await req(relay, route, "POST", undefined, 410);
  await req(management, route, "POST", undefined, 404);
  console.log("PASS: container ticket decrypted once; replay returned 410.");
  for (const [method, path] of [
    ["GET", "/"], ["GET", "/healthz"], ["GET", "/sessions"], ["POST", "/events"],
    ["GET", "/api/v1/sessions"], ["POST", "/api/v1/tickets"], ["GET", "/artifacts/" + session + "/setup.log"]
  ]) await req(relay, path, method, undefined, 404);
  console.log("PASS: container public listener exposes no private routes.");
  const event = await req(management, "/events", "POST", JSON.stringify({
    sessionId: session, sequence: 1, message: "synthetic health event"
  }), 200);
  assert.equal((await event.json()).received, 1);
  const body = "synthetic artifact for a disposable container\n";
  const artifact = "/artifacts/" + session + "/setup.log";
  const expected = createHash("sha256").update(body).digest("hex");
  const receipt = await (await req(management, artifact, "PUT", body, 200)).json();
  assert.equal(receipt.sha256, expected);
  const readback = await (await req(management, artifact, "GET", undefined, 200)).text();
  assert.equal(createHash("sha256").update(readback).digest("hex"), expected);
  console.log("PASS: container private event and artifact readback SHA-256.");
}

const args = process.argv.slice(2);
if (args.length === 3 && args[0] === "--loopback") {
  await smoke(args[1], args[2]);
} else if (args.length === 0) {
  let started = false;
  try {
    docker(["build", "-f", "deploy/hub/Dockerfile", "-t", tag, "."]);
    docker(["run", "-d", "--name", tag, "--read-only", "--cap-drop=ALL",
      "--security-opt=no-new-privileges", "--tmpfs", "/data:uid=65532,gid=65532,mode=0700",
      ...ports.flatMap(port => ["-p", "127.0.0.1::" + port]), tag]);
    started = true;
    await smoke(...ports.map(port => "http://" + docker(["port", tag, port + "/tcp"], true)));
  } finally {
    if (started) docker(["rm", "-f", tag]);
  }
} else {
  throw new Error("Usage: check-hub-container.mjs [--loopback http://127.0.0.1:private http://127.0.0.1:public]");
}
