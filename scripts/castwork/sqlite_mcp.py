#!/usr/bin/env python3
"""A small SQLite MCP server over stdio, standard library only.

It offers the tools of the reference server mcp-server-sqlite
(list_tables, describe_table, read_query, write_query), which no longer
starts with current releases of its dependencies. The Castwork benchmark
uses it for the database task.

Usage: sqlite_mcp.py DB_PATH
"""

import json
import sqlite3
import sys

TOOLS = [
    {
        "name": "list_tables",
        "description": "List the tables in the SQLite database.",
        "inputSchema": {"type": "object", "properties": {}},
    },
    {
        "name": "describe_table",
        "description": "Get the columns of a table.",
        "inputSchema": {
            "type": "object",
            "properties": {"table_name": {"type": "string", "description": "Name of the table"}},
            "required": ["table_name"],
        },
    },
    {
        "name": "read_query",
        "description": "Run a SELECT query and return its rows as JSON objects.",
        "inputSchema": {
            "type": "object",
            "properties": {"query": {"type": "string", "description": "SELECT SQL query"}},
            "required": ["query"],
        },
    },
    {
        "name": "write_query",
        "description": "Run an INSERT, UPDATE or DELETE query.",
        "inputSchema": {
            "type": "object",
            "properties": {"query": {"type": "string", "description": "SQL query"}},
            "required": ["query"],
        },
        "annotations": {"destructiveHint": True},
    },
]


def call(db, name, args):
    if name == "list_tables":
        rows = db.execute("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name").fetchall()
        return [r[0] for r in rows]
    if name == "describe_table":
        table = args["table_name"]
        rows = db.execute("SELECT name, type, \"notnull\", pk FROM pragma_table_info(?)", (table,)).fetchall()
        if not rows:
            raise ValueError("no table " + table)
        return [{"name": r[0], "type": r[1], "notnull": bool(r[2]), "pk": bool(r[3])} for r in rows]
    if name == "read_query":
        q = args["query"]
        if not q.lstrip().upper().startswith(("SELECT", "WITH")):
            raise ValueError("read_query runs SELECT queries only")
        cur = db.execute(q)
        cols = [d[0] for d in cur.description or []]
        return [dict(zip(cols, r)) for r in cur.fetchall()]
    if name == "write_query":
        q = args["query"]
        if q.lstrip().upper().startswith("SELECT"):
            raise ValueError("write_query does not run SELECT queries")
        cur = db.execute(q)
        db.commit()
        return {"affected_rows": cur.rowcount}
    raise ValueError("unknown tool " + name)


def main():
    db = sqlite3.connect(sys.argv[1])
    out = sys.stdout
    for line in sys.stdin:
        try:
            req = json.loads(line)
        except ValueError:
            continue
        if "id" not in req or "method" not in req:
            continue
        method, params = req["method"], req.get("params") or {}
        resp = {"jsonrpc": "2.0", "id": req["id"]}
        if method == "initialize":
            resp["result"] = {
                "protocolVersion": params.get("protocolVersion", "2025-06-18"),
                "capabilities": {"tools": {}},
                "serverInfo": {"name": "sqlite", "version": "1"},
            }
        elif method == "tools/list":
            resp["result"] = {"tools": TOOLS}
        elif method == "tools/call":
            try:
                value = call(db, params.get("name"), params.get("arguments") or {})
                resp["result"] = {"content": [{"type": "text", "text": json.dumps(value)}]}
            except Exception as e:  # the agent sees the message
                resp["result"] = {"content": [{"type": "text", "text": str(e)}], "isError": True}
        elif method == "ping":
            resp["result"] = {}
        else:
            resp["error"] = {"code": -32601, "message": "method not found: " + method}
        out.write(json.dumps(resp) + "\n")
        out.flush()


if __name__ == "__main__":
    main()
