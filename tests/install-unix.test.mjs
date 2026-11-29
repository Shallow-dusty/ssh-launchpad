import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { spawnSync } from "node:child_process";
import { mkdtemp, mkdir, readFile, rm, writeFile } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import test from "node:test";

test("Unix release bootstrap verifies SHA-256 and preserves CLI arguments and status", { skip: process.platform === "win32" }, async t => {
  const dir = await mkdtemp(path.join(os.tmpdir(), "slp-install-test-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const family = process.platform === "darwin" ? "macOS" : "Linux";
  const arch = process.arch === "arm64" ? "ARM64" : "x64";
  const bundle = "SSH-Launchpad_1.0.0_" + family + "_" + arch + "_Portable";
  await mkdir(path.join(dir, bundle));
  await writeFile(path.join(dir, bundle, "ssh-launchpad"), "#!/bin/sh\nprintf '%s\\n' \"$@\"\nexit 10\n");
  const archive = bundle + ".tar.gz";
  const tar = spawnSync("tar", ["-czf", path.join(dir, archive), "-C", dir, bundle], { encoding: "utf8" });
  assert.equal(tar.status, 0, tar.stderr);
  const sum = createHash("sha256").update(await readFile(path.join(dir, archive))).digest("hex");
  const manifest = path.join(dir, "SHA256SUMS");
  const invoke = () => spawnSync("sh", ["scripts/install.sh", "join", "spaced fixture", "--json"], {
    env: { ...process.env, SSH_LAUNCHPAD_RELEASE_DIR: dir, SSH_LAUNCHPAD_VERSION: "1.0.0" },
    encoding: "utf8"
  });
  await writeFile(manifest, sum + "  " + archive + "\n");
  const ran = invoke();
  assert.equal(ran.status, 10, ran.stderr);
  assert.equal(ran.stdout, "join\nspaced fixture\n--json\n");
  await writeFile(manifest, "0".repeat(64) + "  " + archive + "\n");
  const rejected = invoke();
  assert.equal(rejected.status, 8);
  assert.equal(rejected.stdout, "");
  assert.match(rejected.stderr, /SHA-256 mismatch/);
  await writeFile(manifest, (sum + "  " + archive + "\n").repeat(2));
  assert.match(invoke().stderr, /Expected one SHA-256/);
});
