// Exercise the actual Claude exec configuration, without an interactive shell.
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { cpSync, mkdirSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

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
  console.log(
    "Release, cwd, cached launch and hook verified",
    process.platform,
  );
} finally {
  rmSync(temp, { recursive: true, force: true });
}
