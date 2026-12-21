// A small MCP server over fixed files, as the Go tests' fake server.
import readline from "node:readline";
import fs from "node:fs";

const files = {
  "a.json": '{"name":"a","deps":["b"]}',
  "b.json": '{"name":"b","deps":[]}',
  "notes.txt": "plain text",
};
const send = (m) => process.stdout.write(JSON.stringify(m) + "\n");
const text = (s, isError = false) => ({
  content: [{ type: "text", text: s }],
  isError,
});
const path = {
  type: "object",
  properties: { path: { type: "string" } },
  required: ["path"],
};
console.log("server log line that is not JSON");
for await (const line of readline.createInterface({ input: process.stdin })) {
  let req;
  try {
    req = JSON.parse(line);
  } catch {
    continue;
  }
  if (req.id === undefined || !req.method) continue;
  let result;
  switch (req.method) {
    case "initialize":
      result = {
        protocolVersion: "2025-06-18",
        capabilities: { tools: {} },
        serverInfo: { name: "fake" },
      };
      send({ jsonrpc: "2.0", id: "s1", method: "ping" });
      break;
    case "tools/list":
      result = {
        tools: [
          { name: "read_file", description: "Read a file.", inputSchema: path },
          {
            name: "list_dir",
            description: "List file names.",
            inputSchema: { type: "object" },
          },
          {
            name: "write-file",
            description: "Write a file.",
            inputSchema: path,
            annotations: { destructiveHint: true },
          },
        ],
      };
      break;
    case "tools/call": {
      const { name, arguments: args = {} } = req.params;
      if (process.env.CASTWORK_FAKE_LOG)
        fs.appendFileSync(
          process.env.CASTWORK_FAKE_LOG,
          `${name} ${args.path}\n`,
        );
      if (name === "read_file")
        result = files[args.path]
          ? text(files[args.path])
          : text("no file " + args.path, true);
      else if (name === "list_dir")
        result = text(Object.keys(files).join("\n"));
      else if (name === "write-file") result = text("wrote " + args.path);
      else result = text("unexpected", true);
      break;
    }
  }
  send({ jsonrpc: "2.0", id: req.id, result });
}
