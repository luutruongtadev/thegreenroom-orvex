// Runs a Go test binary built with GOOS=js on Castwork's Node host, so the
// Go tests of internal/cast check the Node sandbox and SQLite:
//   GOOS=js GOARCH=wasm go test -exec "node castwork-node/test/go-test-exec.mjs" ./internal/cast
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
process.env.CASTWORK_WASM = process.argv[2];
process.env.CASTWORK_GO_TEST_RUNNER = fileURLToPath(import.meta.url);
process.argv.splice(2, 1);
await import(pathToFileURL(path.join(here, "..", "dist", "castwork.mjs")).href);
