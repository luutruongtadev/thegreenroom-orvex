// End-to-end tests of dist/: Castwork for Node, over MCP stdio, against a
// fake MCP server. Run with npm test after node build.mjs.
import { spawn, spawnSync } from "node:child_process";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import readline from "node:readline";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const castwork = path.join(here, "..", "dist", "castwork.mjs");

function home(config) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "castwork-node-"));
  const log = path.join(dir, "calls.log");
  const base = {
    mcpServers: {
      fs: {
        command: process.execPath,
        args: [path.join(here, "fake-server.mjs")],
        env: { CASTWORK_FAKE_LOG: log },
      },
    },
  };
  fs.writeFileSync(
    path.join(dir, "config.json"),
    JSON.stringify({ ...base, ...config }),
  );
  return { dir, log };
}

// session starts castwork cast mcp and returns call(name, args).
async function session(dir, capabilities = {}) {
  const child = spawn(process.execPath, [castwork, "cast", "mcp"], {
    env: { ...process.env, CASTWORK_HOME: dir },
    stdio: ["pipe", "pipe", "inherit"],
  });
  const waiting = new Map();
  let next = 0;
  const lines = readline.createInterface({ input: child.stdout });
  lines.on("line", (l) => {
    const m = JSON.parse(l);
    if (m.method === "elicitation/create") {
      child.stdin.write(
        JSON.stringify({
          jsonrpc: "2.0",
          id: m.id,
          result: { action: "accept", content: { approve: true } },
        }) + "\n",
      );
      return;
    }
    waiting.get(m.id)?.(m);
  });
  const request = (method, params) =>
    new Promise((resolve) => {
      const id = ++next;
      waiting.set(id, resolve);
      child.stdin.write(
        JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n",
      );
    });
  await request("initialize", { protocolVersion: "2025-06-18", capabilities });
  return {
    tools: async () => (await request("tools/list", {})).result.tools,
    call: async (name, args) => {
      const r = (await request("tools/call", { name, arguments: args })).result;
      const text = r.content[0].text;
      return { error: r.isError, value: r.isError ? text : JSON.parse(text) };
    },
    close: () =>
      new Promise((resolve) => {
        child.on("close", resolve);
        child.stdin.end();
      }),
  };
}

test("codemode runs TypeScript against the tools of a server", async () => {
  const { dir } = home();
  const s = await session(dir);
  try {
    const names = (await s.tools()).map((t) => t.name);
    assert.ok(
      names.includes("codemode") && names.includes("approve"),
      names.join(),
    );
    const r = await s.call("codemode", {
      code: `async () => {
        const list: string = await fs.list_dir({});
        const docs = [];
        for (const f of list.split("\\n").filter((f) => f.endsWith(".json"))) docs.push(await fs.read_file({ path: f }));
        console.log("read", docs.length);
        return { names: docs.map((d: any) => d.name), found: (await cast.search("read")).length > 0 };
      }`,
    });
    assert.equal(r.error, false, JSON.stringify(r.value));
    assert.equal(r.value.status, "completed");
    assert.deepEqual(r.value.result, { names: ["a", "b"], found: true });
    assert.deepEqual(r.value.logs, ["read 2"]);

    const failed = await s.call("codemode", {
      code: `async () => { await fs.read_file({ path: "missing" }) }`,
    });
    assert.equal(failed.error, true);
    assert.match(failed.value, /no file missing/);
  } finally {
    await s.close();
  }
  // The run is in the execution log, which node:sqlite keeps.
  const log = spawnSync(process.execPath, [castwork, "cast", "log"], {
    env: { ...process.env, CASTWORK_HOME: dir },
    encoding: "utf8",
  });
  assert.equal(log.status, 0, log.stderr);
  assert.match(log.stdout, /completed/);
  assert.match(log.stdout, /error/);
});

test("limits stop code that never yields and code that eats memory", async () => {
  const fast = await session(home({ limits: { seconds: 1 } }).dir);
  try {
    const began = Date.now();
    const loop = await fast.call("codemode", {
      code: `async () => { for (;;) {} }`,
    });
    assert.equal(loop.error, true);
    assert.match(loop.value, /stopped after 1s/);
    assert.ok(Date.now() - began < 10000);
    // The server still answers after it.
    const ok = await fast.call("codemode", { code: `async () => 1 + 1` });
    assert.equal(ok.value.result, 2);
  } finally {
    await fast.close();
  }
  const small = await session(home({ limits: { memoryMB: 16 } }).dir);
  try {
    const big = await small.call("codemode", {
      code: `async () => { const a = []; for (;;) a.push(new Array(10000).fill(a.length)); }`,
    });
    assert.equal(big.error, true);
    assert.match(big.value, /out of memory \(limit 16 MB\)/);
  } finally {
    await small.close();
  }
});

test("the sandbox reaches neither Node nor the files", async () => {
  const { dir } = home();
  const s = await session(dir);
  try {
    const r = await s.call("codemode", {
      code: `async () => {
        const seen: string[] = [];
        for (const name of ["fetch", "require", "process", "Buffer", "XMLHttpRequest", "WebSocket", "Deno", "Bun"]) {
          if (typeof (globalThis as any)[name] !== "undefined") seen.push(name);
        }
        try { await import("node:fs"); seen.push("import node:fs"); } catch (e) {}
        try { await import("qjs:std"); seen.push("import qjs:std"); } catch (e) {}
        return seen;
      }`,
    });
    assert.deepEqual(r.value.result, []);
  } finally {
    await s.close();
  }
});

test("a destructive call waits for the person, who answers through elicitation", async () => {
  const { dir, log } = home();
  const s = await session(dir, { elicitation: {} });
  try {
    const r = await s.call("codemode", {
      code: `async () => await fs["write-file"]({ path: "c.json" })`,
    });
    assert.equal(r.error, false, JSON.stringify(r.value));
    assert.equal(r.value.result, "wrote c.json");
    assert.match(fs.readFileSync(log, "utf8"), /write-file c.json/);
  } finally {
    await s.close();
  }
});

test("version and init name Node and this script", () => {
  const v = spawnSync(process.execPath, [castwork, "version"], {
    encoding: "utf8",
  });
  assert.equal(v.status, 0, v.stderr);
  assert.match(v.stdout, /^castwork \S+ \(Node\.js\)/);
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "castwork-node-init-"));
  const init = spawnSync(
    process.execPath,
    [
      castwork,
      "cast",
      "init",
      "--client",
      "codex",
      "--guide=false",
      "--dry-run",
    ],
    {
      env: { ...process.env, CASTWORK_HOME: dir, CODEX_HOME: dir },
      encoding: "utf8",
    },
  );
  assert.equal(init.status, 0, init.stderr + init.stdout);
});
