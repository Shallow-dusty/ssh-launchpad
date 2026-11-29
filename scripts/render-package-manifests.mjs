import { createHash } from "node:crypto";
import { createReadStream } from "node:fs";
import { readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { pathToFileURL } from "node:url";

const targets = {
  MAC_ARM64: ["macOS", "ARM64", "tar.gz"], MAC_AMD64: ["macOS", "x64", "tar.gz"],
  LINUX_ARM64: ["Linux", "ARM64", "tar.gz"], LINUX_AMD64: ["Linux", "x64", "tar.gz"],
  WIN_AMD64: ["Windows", "x64", "zip"], WIN_ARM64: ["Windows", "ARM64", "zip"]
};

export function artifactMatrix(version) {
  if (!/^\d+\.\d+\.\d+(?:-[A-Za-z0-9.-]+)?$/.test(version)) throw new Error("invalid Release version");
  return Object.fromEntries(Object.entries(targets).map(([key, [os, arch, ext]]) => {
    const folder = "SSH-Launchpad_" + version + "_" + os + "_" + arch + "_Portable";
    return [key, { folder, archive: folder + "." + ext }];
  }));
}

async function digest(file) {
  const h = createHash("sha256");
  for await (const chunk of createReadStream(file)) h.update(chunk);
  return h.digest("hex");
}

export async function render(root, directory, version) {
  const entries = artifactMatrix(version);
  const values = { VERSION: version };
  for (const [key, file] of Object.entries(entries)) {
    values[key + "_FOLDER"] = file.folder;
    values[key + "_URL"] = "https://github.com/Shallow-dusty/ssh-launchpad/releases/download/v" + version + "/" + file.archive;
    values[key + "_SHA256"] = await digest(path.join(directory, file.archive));
  }
  for (const [where, name] of [["homebrew", "ssh-launchpad.rb"], ["scoop", "ssh-launchpad.json"]]) {
    const template = await readFile(path.join(root, "packaging", where, name + ".tmpl"), "utf8");
    const content = template.replace(/@([A-Z0-9_]+)@/g, (_, key) => {
      if (!Object.hasOwn(values, key)) throw new Error("unknown package template field " + key);
      return values[key];
    });
    if (where === "scoop") JSON.parse(content);
    await writeFile(path.join(directory, name), content);
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  const [, , dir, version] = process.argv;
  if (!dir || !version) throw new Error("usage: node scripts/render-package-manifests.mjs DIRECTORY VERSION");
  await render(process.cwd(), dir, version);
}
