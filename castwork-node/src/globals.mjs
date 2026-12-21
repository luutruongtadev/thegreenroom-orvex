// Go's runtime for WebAssembly reaches the file system through globalThis.fs
// and must find it before wasm_exec.js runs: this module is imported first.
import fs from "node:fs";
import path from "node:path";

globalThis.fs = fs;
globalThis.path = path;
