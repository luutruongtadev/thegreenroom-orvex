// Builds Castwork for Node into dist/:
//   castwork.wasm  the cast commands of cmd/orvex, compiled with GOOS=js
//   castwork.mjs   the host (src/host.mjs) with Go's wasm_exec.js
//   sandbox.mjs    the worker that runs QuickJS (src/sandbox.mjs)
// Usage: node build.mjs. Needs Go and the devDependencies (npm ci).
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import * as esbuild from "esbuild";

const here = path.dirname(fileURLToPath(import.meta.url));
const root = path.join(here, "..");
const dist = path.join(here, "dist");
const { version } = JSON.parse(
  fs.readFileSync(path.join(here, "package.json"), "utf8"),
);

fs.rmSync(dist, { recursive: true, force: true });
fs.mkdirSync(dist);

// The files of package main that make up Castwork. Listing files makes Go
// ignore their build tags, so castexe.go, the native castCommand, is left out.
const cmd = path.join(root, "cmd", "orvex");
const files = fs
  .readdirSync(cmd)
  .filter(
    (f) =>
      /^cast.*\.go$/.test(f) && !f.endsWith("_test.go") && f !== "castexe.go",
  )
  .concat(["mcpwire.go", "hookfile.go", "version.go"])
  .sort();
const env = { ...process.env, GOOS: "js", GOARCH: "wasm", CGO_ENABLED: "0" };
execFileSync(
  "go",
  [
    "build",
    "-trimpath",
    "-buildvcs=false",
    `-ldflags=-s -w -X main.buildVersion=${version}`,
    "-o",
    path.join(dist, "castwork.wasm"),
    ...files,
  ],
  { cwd: cmd, env, stdio: "inherit" },
);

const goroot = execFileSync("go", ["env", "GOROOT"], {
  encoding: "utf8",
}).trim();
fs.copyFileSync(
  path.join(goroot, "lib", "wasm", "wasm_exec.js"),
  path.join(here, "src", "wasm_exec.js"),
);

const common = {
  bundle: true,
  platform: "node",
  format: "esm",
  target: "node22",
  legalComments: "inline",
  logLevel: "warning",
};
await esbuild.build({
  ...common,
  entryPoints: [path.join(here, "src", "host.mjs")],
  outfile: path.join(dist, "castwork.mjs"),
  banner: { js: "#!/usr/bin/env node" },
});
await esbuild.build({
  ...common,
  entryPoints: [path.join(here, "src", "sandbox.mjs")],
  outfile: path.join(dist, "sandbox.mjs"),
});
fs.chmodSync(path.join(dist, "castwork.mjs"), 0o755);
for (const f of fs.readdirSync(dist).sort()) {
  console.log(`${f}\t${fs.statSync(path.join(dist, f)).size}`);
}
