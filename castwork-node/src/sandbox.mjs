// One Castwork run in a worker thread: QuickJS compiled to WebAssembly,
// with no network, no file system and no Node objects. The code's calls to
// tools are synchronous inside QuickJS, as in the native build: the worker
// posts the call and sleeps on Atomics.wait until the main thread answers.
// Ending the run (deadline, abort) is the main thread's job: it terminates
// the worker, which stops even code that never yields.
import {
  parentPort,
  receiveMessageOnPort,
  workerData,
} from "node:worker_threads";
import { newQuickJSWASMModuleFromVariant } from "quickjs-emscripten-core";
import variant from "@jitl/quickjs-singlefile-mjs-release-sync";

const { script, memory, signal, replies } = workerData;
const flag = new Int32Array(signal);

// ask sends one call to the main thread and waits for its answer.
function ask(op, a, b, c) {
  Atomics.store(flag, 0, 0);
  parentPort.postMessage({ op, a, b, c });
  for (;;) {
    Atomics.wait(flag, 0, 0, 1000);
    const got = receiveMessageOnPort(replies);
    if (got) return got.message;
  }
}

const QuickJS = await newQuickJSWASMModuleFromVariant(variant);
const rt = QuickJS.newRuntime();
rt.setMemoryLimit(memory);
rt.setMaxStackSize(1 << 20);
const vm = rt.newContext();

function hostFunction(name, op, arity) {
  const fn = vm.newFunction(name, (...handles) => {
    const args = handles.map((h) => vm.getString(h));
    if (args.length !== arity) {
      return { error: vm.newError(`${name} takes ${arity} arguments`) };
    }
    const answer = ask(op, ...args);
    if (answer.err !== undefined) return { error: vm.newError(answer.err) };
    return vm.newString(answer.out);
  });
  vm.setProp(vm.global, name, fn);
  fn.dispose();
}
hostFunction("__cast_call", "call", 3);
hostFunction("__cast_meta", "meta", 2);
const log = vm.newFunction("__cast_log", (line) => {
  if (line !== undefined)
    parentPort.postMessage({ op: "log", a: vm.getString(line) });
  return vm.undefined;
});
vm.setProp(vm.global, "__cast_log", log);
log.dispose();

function message(handle) {
  const e = vm.dump(handle);
  handle.dispose();
  if (e && typeof e === "object" && "message" in e) {
    return e.name && e.name !== "Error"
      ? `${e.name}: ${e.message}`
      : String(e.message);
  }
  return typeof e === "string" ? e : JSON.stringify(e);
}

function finish() {
  const evaluated = vm.evalCode(script, "codemode.js");
  if (evaluated.error) return { fail: message(evaluated.error) };
  const promise = evaluated.value;
  for (;;) {
    const state = vm.getPromiseState(promise);
    if (state.type === "fulfilled") {
      promise.dispose();
      const out = vm.getString(state.value);
      state.value.dispose();
      return { done: out };
    }
    if (state.type === "rejected") {
      promise.dispose();
      return { fail: message(state.error) };
    }
    const jobs = rt.executePendingJobs();
    if (jobs.error) {
      promise.dispose();
      return { fail: message(jobs.error) };
    }
    if (jobs.value === 0 && vm.getPromiseState(promise).type === "pending") {
      promise.dispose();
      return { fail: "the code's promise never settled" };
    }
  }
}

let outcome;
try {
  outcome = finish();
} catch (e) {
  outcome = { fail: String(e && e.message ? e.message : e) };
}
parentPort.postMessage(
  outcome.fail !== undefined
    ? { op: "fail", a: outcome.fail }
    : { op: "done", a: outcome.done },
);
