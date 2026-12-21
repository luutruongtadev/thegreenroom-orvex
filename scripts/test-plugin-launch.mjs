// Exercise the actual Claude exec configuration, without an interactive shell.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import {
  cpSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { delimiter, dirname, join } from "node:path";

const temp = mkdtempSync(join(tmpdir(), "orvex plugin "));
try {
  const root = join(temp, "plugin copy");
  cpSync("plugin", root, { recursive: true });
  const config = (file) => JSON.parse(readFileSync(join(root, file), "utf8"));
  const mcp = config(".mcp.json").orvex;
  const hook = config("hooks/hooks.json").hooks.PreToolUse[0].hooks[0];
  const env = {
    ...process.env,
    CLAUDE_PLUGIN_ROOT: root,
    CLAUDE_PLUGIN_DATA: join(temp, "data"),
    ORVEX_HOME: join(temp, "state"),
  };
  if (process.platform === "win32") {
    // GitHub puts Git/bin (including bash.exe) first. Reproduce a normal
    // Git for Windows installation exposing only the public cmd directory.
    for (const key of Object.keys(env)) {
      if (key.toUpperCase() === "PATH") delete env[key];
    }
    env.PATH = join(process.env.ProgramFiles, "Git", "cmd");
    assert.equal(spawnSync("git.exe", ["--version"], { env }).status, 0);
    assert.notEqual(spawnSync("bash.exe", ["--version"], { env }).status, 0);
  }
  const cwd = join(temp, "repo", "sub folder");
  mkdirSync(cwd, { recursive: true });
  cpSync("plugin/examples/solo.yaml", join(cwd, "flow.yaml"));
  const run = ({ command, args }, input = "") => {
    const result = spawnSync(
      command,
      args.map((a) => a.replace("${CLAUDE_PLUGIN_ROOT}", () => root)),
      {
        cwd,
        env,
        input,
        encoding: "utf8",
        timeout: 90000,
      },
    );
    assert.equal(result.status, 0, String(result.error || result.stderr));
    return result;
  };
  run({ command: "git", args: ["init", ".."] });
  const event = JSON.stringify({
    hook_event_name: "PreToolUse",
    session_id: "test",
    tool_name: "Read",
    cwd,
  });
  assert.deepEqual(JSON.parse(run(hook, event).stdout), {});
  assert.deepEqual(mcp.args.slice(-3), ["mcp", "--dev", "--claude"]);
  const validate = {
    ...mcp,
    args: [...mcp.args.slice(0, -3), "validate", "flow.yaml"],
  };
  const cold = run(validate);
  assert.match(cold.stderr, /downloading orvex-/);
  assert.match(cold.stdout, /Solo: valid/);
  assert.doesNotMatch(run(validate).stderr, /downloading/);
  assert.deepEqual(JSON.parse(run(hook, event).stdout), {});
  // Castwork ships the same launcher and pinned binary, and asks the person
  // before an approval without needing the binary.
  for (const file of ["scripts/orvex", "BINARY_VERSION", "SHA256SUMS"]) {
    assert.equal(
      readFileSync(join("castwork-plugin", file), "utf8"),
      readFileSync(join("plugin", file), "utf8"),
      `castwork-plugin/${file} differs from plugin/${file}`,
    );
  }
  assert.equal(
    JSON.parse(
      readFileSync("castwork-plugin/.claude-plugin/plugin.json", "utf8"),
    ).version,
    JSON.parse(readFileSync("plugin/.claude-plugin/plugin.json", "utf8"))
      .version,
  );
  const castRoot = join(temp, "castwork copy");
  cpSync("castwork-plugin", castRoot, { recursive: true });
  const ask = JSON.parse(
    readFileSync(join(castRoot, "hooks/hooks.json"), "utf8"),
  ).hooks.PreToolUse[0];
  assert.match(
    "mcp__plugin_castwork_castwork__approve",
    new RegExp(ask.matcher),
  );
  assert.match("mcp__castwork__approve_snippet", new RegExp(ask.matcher));
  assert.doesNotMatch(
    "mcp__plugin_castwork_castwork__codemode",
    new RegExp(ask.matcher),
  );
  const decision = spawnSync(
    ask.hooks[0].command,
    ask.hooks[0].args.map((a) =>
      a.replace("${CLAUDE_PLUGIN_ROOT}", () => castRoot),
    ),
    { cwd, env, input: "{}", encoding: "utf8", timeout: 30000 },
  );
  assert.equal(decision.status, 0, String(decision.error || decision.stderr));
  assert.equal(
    JSON.parse(decision.stdout).hookSpecificOutput.permissionDecision,
    "ask",
  );
  // Castwork for Node.js, downloaded from the same release and checked
  // against NODE_SHA256SUMS, answers MCP as the native binary does.
  const castMcp = JSON.parse(
    readFileSync(join(castRoot, ".mcp.json"), "utf8"),
  ).castwork;
  const initialize = JSON.stringify({
    jsonrpc: "2.0",
    id: 1,
    method: "initialize",
    params: { protocolVersion: "2025-06-18", capabilities: {} },
  });
  for (const runtime of ["node", "native"]) {
    const served = spawnSync(
      castMcp.command,
      castMcp.args.map((a) =>
        a.replace("${CLAUDE_PLUGIN_ROOT}", () => castRoot),
      ),
      {
        cwd,
        env: {
          ...env,
          CLAUDE_PLUGIN_ROOT: castRoot,
          PATH: env.PATH + delimiter + dirname(process.execPath),
          CASTWORK_RUNTIME: runtime,
          CASTWORK_HOME: join(temp, "castwork"),
        },
        input: initialize + "\n",
        encoding: "utf8",
        timeout: 120000,
      },
    );
    assert.equal(served.status, 0, String(served.error || served.stderr));
    assert.equal(
      JSON.parse(served.stdout.split("\n")[0]).result.serverInfo.version,
      readFileSync("castwork-plugin/BINARY_VERSION", "utf8").trim(),
      runtime,
    );
  }
  // CASTWORK_NODE picks the node, which may not be the one on PATH, and
  // never lets the native binary start instead. A fresh cache shows that
  // nothing native was downloaded.
  const slash = (p) => p.replaceAll("\\", "/");
  const fresh = join(temp, "fresh data");
  const serve = (extra) =>
    spawnSync(
      castMcp.command,
      castMcp.args.map((a) =>
        a.replace("${CLAUDE_PLUGIN_ROOT}", () => castRoot),
      ),
      {
        cwd,
        env: {
          ...env,
          CLAUDE_PLUGIN_ROOT: castRoot,
          CLAUDE_PLUGIN_DATA: fresh,
          CASTWORK_HOME: join(temp, "castwork"),
          ...extra,
        },
        input: initialize + "\n",
        encoding: "utf8",
        timeout: 120000,
      },
    );
  const nodes = join(temp, "chosen node");
  mkdirSync(nodes);
  const marker = join(temp, "chosen node ran");
  const chosen = join(nodes, "node");
  writeFileSync(
    chosen,
    `#!/bin/sh\necho ran > "${slash(marker)}"\nexec "${slash(process.execPath)}" "$@"\n`,
    { mode: 0o755 },
  );
  const picked = serve({ CASTWORK_NODE: chosen });
  assert.equal(picked.status, 0, String(picked.error || picked.stderr));
  assert.ok(existsSync(marker), "CASTWORK_NODE was not the node that ran");
  assert.doesNotMatch(picked.stderr, /downloading orvex-/);
  const old = join(nodes, "old");
  writeFileSync(old, "#!/bin/sh\necho 19.9.0\n", { mode: 0o755 });
  const tooOld = serve({ CASTWORK_NODE: old });
  assert.equal(tooOld.status, 2, tooOld.stderr);
  assert.match(tooOld.stderr, /needs Node\.js 22\.16 or later; .* is 19\.9\.0/);
  assert.doesNotMatch(tooOld.stderr, /downloading orvex-/);
  const missing = serve({ CASTWORK_NODE: join(nodes, "missing") });
  assert.equal(missing.status, 2, missing.stderr);
  assert.match(missing.stderr, /CASTWORK_NODE is .*missing/);
  if (process.platform === "win32") {
    // On Windows, auto prefers a recent node on PATH to the native binary.
    const auto = serve({
      PATH: env.PATH + delimiter + dirname(process.execPath),
    });
    assert.equal(auto.status, 0, String(auto.error || auto.stderr));
    assert.doesNotMatch(auto.stderr, /downloading orvex-/);
  }
  console.log(
    "Release, cwd, cached launch and hook verified",
    process.platform,
  );
} finally {
  rmSync(temp, { recursive: true, force: true });
}
