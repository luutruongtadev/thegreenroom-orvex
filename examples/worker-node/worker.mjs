// Sample Orvex worker in Node.js. It handles the "pay" service task of
// examples/verify/before.yaml over gRPC, the same way as examples/worker.
//
//   ORVEX_DEV=1 ./orvex engine             # terminal 1
//   npm ci && npm start                     # terminal 2, in this folder
//
// For a real server set ORVEX_ADDR to the TLS address, ORVEX_TLS=1 and
// ORVEX_TOKEN to an API key with the worker role (or an OIDC token).
import { fileURLToPath } from "node:url";
import grpc from "@grpc/grpc-js";
import loader from "@grpc/proto-loader";

const addr = process.env.ORVEX_ADDR || "127.0.0.1:8789";
const tenant = process.env.ORVEX_TENANT || "demo";
const type = process.env.ORVEX_WORKER || "pay";
const lease = 30;

const definition = loader.loadSync("orvex/worker/v1/worker.proto", {
  includeDirs: [fileURLToPath(new URL("../../proto", import.meta.url))],
  longs: Number,
  defaults: true,
  oneofs: true,
});
const { Worker } = grpc.loadPackageDefinition(definition).orvex.worker.v1;
const credentials =
  process.env.ORVEX_TLS === "1"
    ? grpc.credentials.combineChannelCredentials(
        grpc.credentials.createSsl(),
        grpc.credentials.createFromMetadataGenerator((_, done) => {
          const md = new grpc.Metadata();
          md.set("authorization", "Bearer " + process.env.ORVEX_TOKEN);
          done(null, md);
        }),
      )
    : grpc.credentials.createInsecure();
const client = new Worker(addr, credentials);
const call = (method, request, seconds = 15) =>
  new Promise((resolve, reject) =>
    client[method](
      request,
      { deadline: Date.now() + seconds * 1000 },
      (err, res) => (err ? reject(err) : resolve(res)),
    ),
  );

// google.protobuf.Struct <-> plain objects. Numbers arrive as doubles.
const fromValue = (v) =>
  v.kind === "structValue"
    ? fromStruct(v.structValue)
    : v.kind === "listValue"
      ? v.listValue.values.map(fromValue)
      : v.kind === "nullValue"
        ? null
        : v[v.kind];
const fromStruct = (s) =>
  Object.fromEntries(
    Object.entries(s?.fields || {}).map(([k, v]) => [k, fromValue(v)]),
  );
const toValue = (v) =>
  v === null || v === undefined
    ? { nullValue: 0 }
    : typeof v === "number"
      ? { numberValue: v }
      : typeof v === "string"
        ? { stringValue: v }
        : typeof v === "boolean"
          ? { boolValue: v }
          : Array.isArray(v)
            ? { listValue: { values: v.map(toValue) } }
            : { structValue: toStruct(v) };
const toStruct = (o) => ({
  fields: Object.fromEntries(
    Object.entries(o || {}).map(([k, v]) => [k, toValue(v)]),
  ),
});

// Replace with real work. Use job.idempotencyKey so a repeated attempt
// charges once.
async function handle(job, variables) {
  console.log(
    `charge ${variables.amount} for ${job.businessKey} (key ${job.idempotencyKey}, attempt ${job.failures + 1})`,
  );
  return {};
}

async function run(job) {
  const key = {
    tenant,
    instanceId: job.instanceId,
    step: job.step,
    revision: job.revision,
    lease: job.lease,
  };
  let lost = false;
  const beat = setInterval(
    () => {
      call("Heartbeat", { job: key }).catch((err) => {
        // ABORTED: the lease is gone, so this attempt must not report.
        if (err.code === grpc.status.ABORTED) lost = true;
      });
    },
    (lease * 1000) / 3,
  );
  try {
    const output = await handle(job, fromStruct(job.variables));
    if (!lost)
      await call("CompleteJob", { job: key, output: toStruct(output) });
  } catch (err) {
    if (!lost)
      // An error with a bpmnCode leaves by the model's error event.
      if (err.bpmnCode)
        await call("ThrowError", {
          job: key,
          code: err.bpmnCode,
          message: String(err.message || ""),
        });
      else
        await call("FailJob", { job: key, reason: String(err.message || err) });
  } finally {
    clearInterval(beat);
  }
}

let stopping = false;
process.on("SIGINT", () => (stopping = true));
process.on("SIGTERM", () => (stopping = true));
console.log(`worker ${type} waiting for jobs in tenant ${tenant}`);
let backoff = 0;
while (!stopping) {
  try {
    const { jobs } = await call(
      "ActivateJobs",
      {
        tenant,
        worker: type,
        maxJobs: 4,
        waitSeconds: 20,
        leaseSeconds: lease,
      },
      30,
    );
    backoff = 0;
    await Promise.all(jobs.map(run));
  } catch (err) {
    if (
      [
        grpc.status.UNAUTHENTICATED,
        grpc.status.PERMISSION_DENIED,
        grpc.status.INVALID_ARGUMENT,
      ].includes(err.code)
    )
      throw err;
    backoff = Math.min(Math.max(backoff * 2, 500), 30000);
    console.error(`activate: ${err.message}; retrying in ${backoff} ms`);
    await new Promise((r) => setTimeout(r, backoff));
  }
}
client.close();
