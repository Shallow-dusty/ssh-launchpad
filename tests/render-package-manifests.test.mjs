import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { artifactMatrix, render } from "../scripts/render-package-manifests.mjs";

test("formulas and manifests bind actual portable assets for six targets", async t => {
  const dir = await mkdtemp(path.join(os.tmpdir(), "slp-manifests-"));
  t.after(() => rm(dir, { recursive: true, force: true }));
  const matrix = artifactMatrix("1.0.0");
  const names = Object.values(matrix).map(x => x.archive);
  assert.equal(new Set(names).size, 6);
  await assert.rejects(render(process.cwd(), dir, "1.0.0"), /ENOENT/);
  for (const name of names) await writeFile(path.join(dir, name), name);
  await render(process.cwd(), dir, "1.0.0");
  const scoop = JSON.parse(await readFile(path.join(dir, "ssh-launchpad.json"), "utf8"));
  const brew = await readFile(path.join(dir, "ssh-launchpad.rb"), "utf8");
  for (const [key, row] of Object.entries(matrix)) {
    const sha = createHash("sha256").update(row.archive).digest("hex");
    if (key.startsWith("WIN_")) {
      const arch = scoop.architecture[key.endsWith("ARM64") ? "arm64" : "64bit"];
      assert.equal(arch.hash, sha);
      assert.equal(arch.extract_dir, row.folder);
      assert.ok(arch.url.endsWith(row.archive));
    } else {
      assert.ok(brew.includes(row.archive));
      assert.ok(brew.includes(sha));
    }
  }
});
