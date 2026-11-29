import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import os from "node:os";
import { spawnSync } from "node:child_process";
import test from "node:test";
import { commandsFor, executeCommands, profiles, scannerVersions, selectedCommands } from "../scripts/check.mjs";

function quiet(t) {
  const log = console.log;
  console.log = () => {};
  t.after(() => { console.log = log; });
}

test("quick/full/release retain local gates without publishing or installing", () => {
  assert.deepEqual(profiles.quick, ["go", "types", "docs"]);
  const release = selectedCommands("release", "linux").map(step => step.argv.join(" ")).join("\n");
  for (const gate of ["go test -p 1 ./...", "go test -p 1 -race ./...", "go vet ./...", "test:e2e", "check-docs.mjs", "shellcheck", "staticcheck@v0.7.0", "govulncheck@v1.6.0", "gosec@v2.28.0"]) assert.ok(release.includes(gate), gate);
  assert.doesNotMatch(release, /\baz\b|\bsudo\b|ssh-launchpad apply|release create|installer-upgrade-smoke/);
  assert.deepEqual(commandsFor("vuln"), [["go", "run", scannerVersions.govulncheck, "./..."]]);
  assert.deepEqual(commandsFor("security").at(-1), ["go", "run", scannerVersions.gosec, "-exclude-generated", "-exclude-dir=build", "-severity", "high", "./..."]);
});

test("native platform selection preserves Windows Pester and Unix syntax checks", () => {
  assert.deepEqual(commandsFor("scripts", "win32"), [["pwsh", "-NoProfile", "-NonInteractive", "-File", "scripts/check-pester.ps1"]]);
  assert.equal(commandsFor("scripts", "linux")[1].at(-2), "TestGeneratedUnixCommandSyntaxAndShellCheck");
  const cli = commandsFor("go", "win32").find(argv => argv.at(-1) === "./cmd/ssh-launchpad");
  const output = cli[cli.indexOf("-o") + 1];
  assert.equal(output, "build/cli/ssh-launchpad.exe");
  const wails = JSON.parse(fs.readFileSync("wails.json", "utf8"));
  assert.notEqual(output.toLowerCase(), `build/bin/${wails.outputfilename}.exe`.toLowerCase());
  assert.ok(commandsFor("go", "win32").some(argv => argv.includes("build/cli/ssh-launchpad-hub.exe")));
  assert.deepEqual(commandsFor("hub-container"), [[process.execPath, "scripts/check-hub-container.mjs"]]);
});

test("a failed command stops later checks and is not converted into a pass", t => {
  quiet(t);
  const seen = [];
  const commands = [{ group: "test", argv: ["go", "first"] }, { group: "test", argv: ["go", "second"] }];
  assert.throws(() => executeCommands(commands, "/fixture", (command, args) => { seen.push(args[0]); return { status: 7 }; }), /failed \(7\)/);
  assert.deepEqual(seen, ["first"]);
});

test("launch errors propagate and only the fixed Windows pnpm shim uses a shell", t => {
  quiet(t);
  const options = [];
  const root = path.resolve("fixture");
  executeCommands([{ group: "types", argv: commandsFor("types")[0] }, { group: "go", argv: ["go", "vet", "./..."] }], root, (command, args, option) => { options.push(option); return { status: 0 }; }, "win32");
  assert.equal(options[0].cwd, path.join(root, "frontend"));
  assert.equal(options[1].cwd, root);
  assert.equal(options[0].shell, true);
  assert.equal(options[1].shell, false);
  assert.throws(() => executeCommands([{ group: "go", argv: ["go"] }], "/fixture", () => ({ error: new Error("missing executable") })), /missing executable/);
});

test("scanner tools use go.mod's toolchain even with a newer host compiler", t => {
  quiet(t);
  const pin = /^go (\S+)/m.exec(fs.readFileSync("go.mod", "utf8"))[1];
  for (const group of ["security", "vuln"]) {
    executeCommands(selectedCommands(group), process.cwd(), (_cmd, _args, options) => {
      assert.equal(options.env.GOTOOLCHAIN, `go${pin}`);
      return { status: 0 };
    });
  }
});

test("unknown selections fail before executing commands", () => {
  assert.throws(() => selectedCommands("not-a-group"), /Unknown check group/);
  const result = spawnSync(process.execPath, ["scripts/check.mjs", "not-a-group"], { encoding: "utf8" });
  assert.equal(result.status, 1);
  assert.match(result.stderr, /Unknown check group/);
});

test("Git treats a CRLF-only Go manifest rewrite as unchanged", t => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "slp-eol-"));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const git = (...args) => {
    const result = spawnSync("git", args, { cwd: root, encoding: "utf8" });
    assert.equal(result.status, 0, result.stderr);
    return result.stdout;
  };
  git("init", "-q");
  git("config", "core.autocrlf", "false");
  fs.copyFileSync(".gitattributes", path.join(root, ".gitattributes"));
  for (const file of ["go.mod", "go.sum"]) fs.writeFileSync(path.join(root, file), "fixture\n");
  git("add", "--", ".gitattributes", "go.mod", "go.sum");
  for (const file of ["go.mod", "go.sum"]) fs.writeFileSync(path.join(root, file), "fixture\r\n");
  git("diff", "--exit-code", "--", "go.mod", "go.sum");
});

test("CI and release use the same gates and keep scanner pins in one implementation", () => {
  const ci = fs.readFileSync(".github/workflows/ci.yml", "utf8");
  const release = fs.readFileSync(".github/workflows/release.yml", "utf8");
  assert.ok(ci.includes("node scripts/check.mjs release"));
  for (const group of ["go", "ui", "docs", "scripts"]) assert.ok(release.includes(`node scripts/check.mjs ${group}`));
  const { packageManager } = JSON.parse(fs.readFileSync("frontend/package.json", "utf8"));
  assert.match(packageManager, /^pnpm@\d+\.\d+\.\d+$/);
  for (const workflow of [ci, release]) {
    const setups = workflow.match(/uses: pnpm\/action-setup[^\n]*\n[^\n]*\n[^\n]*/g);
    assert.ok(setups?.length);
    for (const setup of setups) assert.match(setup, /package_json_file: frontend\/package\.json$/);
    assert.doesNotMatch(workflow, /govulncheck@latest|Invoke-Pester -Path tests -CI/);
  }
  assert.ok(ci.includes("node scripts/check.mjs vuln"));
  assert.ok(ci.includes("node scripts/check.mjs hub-container"));
  assert.ok(release.includes("node scripts/check.mjs security"));
  assert.ok(release.includes("node scripts/check.mjs race"));
});
