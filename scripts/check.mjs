import fs from "node:fs";
import path from "node:path";
import { spawnSync } from "node:child_process";
import { fileURLToPath, pathToFileURL } from "node:url";

export const scannerVersions = {
  staticcheck: "honnef.co/go/tools/cmd/staticcheck@v0.7.0",
  govulncheck: "golang.org/x/vuln/cmd/govulncheck@v1.6.0",
  gosec: "github.com/securego/gosec/v2/cmd/gosec@v2.28.0"
};

export const profiles = {
  quick: ["go", "types", "docs"],
  full: ["go", "race", "ui", "docs", "scripts"],
  release: ["go", "race", "ui", "docs", "scripts", "security"]
};

export function commandsFor(group, platform = process.platform) {
  switch (group) {
    case "go": return [
      ["go", "test", "-p", "1", "./..."],
      ["go", "vet", "./..."],
      ["go", "build", "-trimpath", "-o", `build/cli/ssh-launchpad${platform === "win32" ? ".exe" : ""}`, "./cmd/ssh-launchpad"],
      ["go", "build", "-trimpath", "-o", `build/cli/ssh-launchpad-hub${platform === "win32" ? ".exe" : ""}`, "./cmd/ssh-launchpad-hub"]
    ];
    case "hub-container": return [[process.execPath, "scripts/check-hub-container.mjs"]];
    case "race": return [["go", "test", "-p", "1", "-race", "./..."]];
    case "types": return [["pnpm", "run", "typecheck"]];
    case "ui": return [
      ["pnpm", "audit", "--audit-level", "high"],
      ["pnpm", "run", "test:e2e"]
    ];
    case "docs": return [
      [process.execPath, "--test", "tests/docs-links.test.mjs", "tests/check-runner.test.mjs", "tests/render-package-manifests.test.mjs"],
      [process.execPath, "scripts/check-docs.mjs"]
    ];
    case "scripts": return platform === "win32"
      ? [["pwsh", "-NoProfile", "-NonInteractive", "-File", "scripts/check-pester.ps1"]]
      : [
        ["shellcheck", "scripts/internal/linux-shellcheck.sh", "scripts/bootstrap.sh", "scripts/install.sh", "scripts/new-offline-pack.sh", "packaging/launchers/Start SSH Launchpad.command"],
        ["go", "test", "-p", "1", "./internal/launchpad", "-run", "TestGeneratedUnixCommandSyntaxAndShellCheck", "-count=1"],
        [process.execPath, "--test", "tests/install-unix.test.mjs"]
      ];
    case "vuln": return [["go", "run", scannerVersions.govulncheck, "./..."]];
    case "security": return [
      ["go", "run", scannerVersions.staticcheck, "./..."],
      ...commandsFor("vuln", platform),
      // build/ holds ignored, standalone repro tools and generated artifacts,
      // not production packages; gosec walks it even when go list ignores it.
      ["go", "run", scannerVersions.gosec, "-exclude-generated", "-exclude-dir=build", "-severity", "high", "./..."]
    ];
    default: throw new Error(`Unknown check group: ${group}`);
  }
}

export function selectedCommands(selection, platform = process.platform) {
  const groups = Object.hasOwn(profiles, selection) ? profiles[selection] : [selection];
  return groups.flatMap(group => commandsFor(group, platform).map(argv => ({ group, argv })));
}

export function executeCommands(commands, root, spawn = spawnSync, platform = process.platform) {
  for (const { group, argv } of commands) {
    const [command, ...args] = argv;
    console.log(`[check:${group}] ${argv.join(" ")}`);
    // pnpm is a .cmd shim on Windows. Only this fixed command uses a shell;
    // selections are validated before execution and no user arguments are forwarded.
    // Corepack resolves the packageManager pin from the current directory.
    const cwd = command === "pnpm" ? path.join(root, "frontend") : root;
    let env;
    if (command === "go" && (group === "security" || group === "vuln")) {
      const version = /^go (\d+\.\d+\.\d+)\s*$/m.exec(fs.readFileSync(path.join(root, "go.mod"), "utf8"))?.[1];
      if (!version) throw new Error("Security scanners require the patch-level toolchain from go.mod");
      env = { ...process.env, GOTOOLCHAIN: `go${version}` };
    }
    const result = spawn(command, args, { cwd, env, stdio: "inherit", shell: platform === "win32" && command === "pnpm" });
    if (result.error) throw result.error;
    if (result.status !== 0) throw new Error(`${command} failed (${result.status ?? result.signal ?? "unknown"})`);
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  try {
    if (process.argv.length > 3) throw new Error("Usage: node scripts/check.mjs [quick|full|release|go|race|types|ui|docs|scripts|vuln|security|hub-container]");
    const selection = process.argv[2] ?? "quick";
    const commands = selectedCommands(selection);
    const root = fileURLToPath(new URL("../", import.meta.url));
    fs.mkdirSync(path.join(root, "build", "cli"), { recursive: true });
    executeCommands(commands, root);
    console.log(`PASS: ${selection} local checks. No live system acceptance or release publishing was performed.`);
  } catch (error) {
    console.error(error.message);
    process.exitCode = 1;
  }
}
