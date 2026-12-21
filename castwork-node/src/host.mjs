// Castwork for Node.js. The Castwork code is the same Go code as the orvex
// binary, compiled to WebAssembly (castwork.wasm). Node runs it and lends it
// what WebAssembly cannot do on its own:
//
//   - the sandbox: QuickJS, in a worker thread (sandbox.mjs);
//   - the execution log: SQLite through node:sqlite;
//   - the MCP servers: child processes;
//   - stdin and stdout, for the MCP connection to the agent.
//
// See docs/castwork.md, "Castwork cho Node.js".
import "./globals.mjs";
import "./wasm_exec.js";
import { spawn as spawnChild } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { MessageChannel, Worker } from "node:worker_threads";

const here = path.dirname(fileURLToPath(import.meta.url));
const [major, minor] = process.versions.node.split(".").map(Number);
if (major < 22 || (major === 22 && minor < 16)) {
  fs.writeSync(
    2,
    `castwork: Node.js 22.16 or later is required, this is ${process.versions.node}\n`,
  );
  process.exit(2);
}
// node:sqlite prints an ExperimentalWarning on Node 22; stdout stays clean
// either way, but the warning on stderr looks like a failure in MCP logs.
const emit = process.emitWarning;
process.emitWarning = (warning, ...rest) => {
  const text = typeof warning === "string" ? warning : warning?.message;
  if (typeof text === "string" && text.includes("SQLite")) return;
  return emit.call(process, warning, ...rest);
};
const { DatabaseSync } = await import("node:sqlite");

// ---- the sandbox -------------------------------------------------------

// sandbox runs one script. h has call(connector, method, args, reply),
// meta(op, arg, reply), log(line), done(json) and fail(message); reply takes
// (error, out). The returned stop() ends the run at once.
function sandbox(script, memory, h) {
  const signal = new SharedArrayBuffer(4);
  const flag = new Int32Array(signal);
  const { port1, port2 } = new MessageChannel();
  const worker = new Worker(path.join(here, "sandbox.mjs"), {
    workerData: { script, memory, signal, replies: port2 },
    transferList: [port2],
    // QuickJS bounds its own heap; this bounds the worker around it.
    resourceLimits: {
      maxOldGenerationSizeMb: 64 + Math.ceil(memory / (1 << 20)) * 2,
    },
    stdout: true,
    stderr: true,
  });
  let over = false;
  const end = () => {
    if (over) return;
    over = true;
    port1.close();
    worker.terminate();
  };
  const answer = (err, out) => {
    if (over) return;
    port1.postMessage(err ? { err: String(err) } : { out: String(out) });
    Atomics.store(flag, 0, 1);
    Atomics.notify(flag, 0);
  };
  worker.on("message", (m) => {
    if (over) return;
    switch (m.op) {
      case "call":
        h.call(m.a, m.b, m.c, answer);
        break;
      case "meta":
        h.meta(m.a, m.b, answer);
        break;
      case "log":
        h.log(m.a);
        break;
      case "done":
        end();
        h.done(m.a);
        break;
      case "fail":
        end();
        h.fail(m.a);
        break;
    }
  });
  worker.on("error", (e) => {
    if (over) return;
    end();
    const text = String(e?.message ?? e);
    h.fail(e?.code === "ERR_WORKER_OUT_OF_MEMORY" ? "out of memory" : text);
  });
  worker.on("exit", () => {
    if (over) return;
    end();
    h.fail("the sandbox stopped");
  });
  return { stop: end };
}

// ---- SQLite ------------------------------------------------------------

const databases = new Map();
let nextDatabase = 0;

function bind(params) {
  return (params ?? []).map((v) => (typeof v === "boolean" ? (v ? 1 : 0) : v));
}

const sqlite = {
  open(file) {
    const db = new DatabaseSync(file);
    db.exec(
      "PRAGMA busy_timeout = 5000; PRAGMA journal_mode = WAL; PRAGMA foreign_keys = ON;",
    );
    const id = ++nextDatabase;
    databases.set(id, db);
    return id;
  },
  close(id) {
    databases.get(id)?.close();
    databases.delete(id);
  },
  // exec runs statements that take no parameters, such as a schema.
  exec(id, sql) {
    databases.get(id).exec(sql);
  },
  run(id, sql, params) {
    const r = databases
      .get(id)
      .prepare(sql)
      .run(...bind(params));
    return { changes: Number(r.changes), last: Number(r.lastInsertRowid) };
  },
  query(id, sql, params) {
    const stmt = databases.get(id).prepare(sql);
    stmt.setReturnArrays(true);
    const rows = stmt.all(...bind(params));
    return {
      columns: stmt.columns().map((c) => c.name),
      rows: rows.map((row) =>
        row.map((v) => (typeof v === "bigint" ? Number(v) : v)),
      ),
    };
  },
};

// ---- MCP servers -------------------------------------------------------

// spawn starts one MCP server. env holds only the server's own variables;
// they are added to this process's environment, as the native build does.
function spawn(command, args, cwd, env, onOut, onErr, onExit) {
  let child;
  try {
    child = spawnChild(command, args, {
      cwd: cwd || undefined,
      env: { ...process.env, ...env },
      stdio: ["pipe", "pipe", "pipe"],
      windowsHide: true,
      // Windows starts .cmd and .bat (npx, uvx shims) only through a shell.
      shell: process.platform === "win32" && /\.(cmd|bat)$/i.test(command),
    });
  } catch (e) {
    return { error: String(e?.message ?? e) };
  }
  let exited = false;
  child.stdout.on("data", (b) =>
    onOut(new Uint8Array(b.buffer, b.byteOffset, b.byteLength)),
  );
  child.stderr.on("data", (b) =>
    onErr(new Uint8Array(b.buffer, b.byteOffset, b.byteLength)),
  );
  child.stdin.on("error", () => {});
  const exit = (err) => {
    if (exited) return;
    exited = true;
    onExit(err ? String(err.message ?? err) : "");
  };
  child.on("error", exit);
  child.on("close", () => exit());
  return {
    write(bytes, done) {
      if (exited || child.stdin.destroyed) return done("the server has exited");
      child.stdin.write(Buffer.from(bytes), (e) =>
        done(e ? String(e.message) : ""),
      );
    },
    closeStdin() {
      child.stdin.end();
    },
    kill() {
      child.kill();
    },
  };
}

// ---- stdin and stdout --------------------------------------------------

const stdin = {
  // listen hands each chunk of stdin to onData, then calls onEnd once.
  listen(onData, onEnd) {
    process.stdin.on("data", (b) =>
      onData(new Uint8Array(b.buffer, b.byteOffset, b.byteLength)),
    );
    process.stdin.on("end", () => onEnd());
    process.stdin.on("error", () => onEnd());
  },
};

function writeStdout(bytes, done) {
  process.stdout.write(Buffer.from(bytes), (e) =>
    done(e ? String(e.message) : ""),
  );
}

// ---- Go ----------------------------------------------------------------

// The Go side reads only the variables it needs: WebAssembly gives the
// program's environment a few kilobytes, less than many shells hold.
// MCP servers still get the whole environment, from spawn.
function goEnv() {
  const env = { HOME: os.homedir(), TMPDIR: os.tmpdir() };
  for (const [k, v] of Object.entries(process.env)) {
    if (/^(ORVEX_|CASTWORK_|CLAUDE_CONFIG_DIR$|CODEX_HOME$)/.test(k))
      env[k] = v;
  }
  return env;
}

globalThis.castworkHost = {
  sandbox,
  sqlite,
  spawn,
  stdin,
  writeStdout,
  getenv: (name) => process.env[name] ?? null,
  // How to start this program again, for cast init.
  command: [process.execPath, fileURLToPath(import.meta.url)],
};

const go = new globalThis.Go();
go.argv = ["castwork", ...process.argv.slice(2)];
go.env = goEnv();
go.exit = (code) => {
  process.exitCode = code;
  // Let stdout drain before Node exits.
  process.stdout.write("", () => process.exit(code));
};
// CASTWORK_WASM runs another program on this host: test/go-test-exec.mjs
// runs the Go tests of internal/cast this way.
const wasm = fs.readFileSync(
  process.env.CASTWORK_WASM || path.join(here, "castwork.wasm"),
);
const { instance } = await WebAssembly.instantiate(wasm, go.importObject);
process.on("exit", (code) => {
  if (code === 0 && !go.exited) {
    // Node exits when nothing is pending: make Go report the deadlock.
    go._pendingEvent = { id: 0 };
    go._resume();
  }
});
await go.run(instance);
