#!/usr/bin/env python3
"""Castwork benchmark: the same multi-step tasks, with the MCP servers
given to Claude Code directly and through Castwork's codemode tool.

Each run starts `claude -p` on fresh data with only MCP tools, then
checks the answer and the files it left. Runs cost money: about $0.10 to
$0.60 each. See docs/castwork.md, "Benchmark".

  python3 scripts/castwork/bench.py --runs 1
  python3 scripts/castwork/bench.py --tasks deps,sales --configs castwork
  python3 scripts/castwork/bench.py --context      # initial context only
"""

import argparse
import json
import os
import random
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import time

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
FS_SERVER = ["npx", "-y", "@modelcontextprotocol/server-filesystem@2026.8.31"]


# Tasks: each makes its data in dir, gives a prompt, and checks the reply
# and the files. Data comes from a fixed seed, so runs compare.


def make_deps(dir, seed, n=120):
    rnd = random.Random(seed)
    svc = os.path.join(dir, "services")
    os.makedirs(svc)
    names = ["svc%03d" % i for i in range(n)]
    ghosts = ["ghost-%d" % i for i in range(3)] + ["db"]
    missing = {}
    for name in names:
        deps = rnd.sample(names, rnd.randint(0, 4))
        deps = [d for d in deps if d != name]
        if rnd.random() < 0.06:
            g = rnd.choice(ghosts)
            deps.append(g)
            missing.setdefault(g, []).append(name)
        owner = rnd.choice(["team-a", "team-b", "team-c", "team-d"])
        with open(os.path.join(svc, name + ".json"), "w") as f:
            json.dump({"name": name, "owner": owner, "deps": deps, "port": 8000 + rnd.randint(0, 999)}, f, indent=2)
    prompt = (
        "The directory %s/services holds one JSON file per service, each with \"name\", \"owner\" and a \"deps\" "
        "list of service names. Find every dependency that names a service with no file in that directory. "
        "Write %s/report.md listing each missing dependency, the services that need it, and their owners. "
        "Then reply with the number of missing dependencies." % (dir, dir)
    )

    def check(reply):
        report = read(os.path.join(dir, "report.md"))
        problems = [m for m in missing if m not in report]
        problems += [s for users in missing.values() for s in users if s not in report]
        if str(len(missing)) not in reply:
            problems.append("reply lacks %d" % len(missing))
        return problems

    return prompt, check


def make_dupkeys(dir, seed, n=80):
    rnd = random.Random(seed)
    cfg = os.path.join(dir, "config")
    os.makedirs(cfg)
    keys = ["PORT", "HOST", "LOG_LEVEL", "DB_URL", "CACHE_TTL", "TIMEOUT", "REGION", "FEATURE_X", "WORKERS", "API_KEY_REF"]
    dups = {}
    for i in range(n):
        name = "app%02d.env" % i
        chosen = rnd.sample(keys, rnd.randint(4, 8))
        lines = ["# %s" % name] + ["%s=%s" % (k, rnd.randint(1, 999)) for k in chosen]
        if rnd.random() < 0.1:
            k = rnd.choice(chosen)
            lines.insert(rnd.randint(2, len(lines)), "%s=%s" % (k, rnd.randint(1, 999)))
            dups[name] = k
        with open(os.path.join(cfg, name), "w") as f:
            f.write("\n".join(lines) + "\n")
    prompt = (
        "The directory %s/config holds .env files of KEY=VALUE lines (lines starting with # are comments). "
        "Find every file that sets the same key more than once. Write %s/dupkeys.md with one line per such "
        "file: the file name and the repeated keys. Then reply with the number of files." % (dir, dir)
    )

    def check(reply):
        report = read(os.path.join(dir, "dupkeys.md"))
        problems = []
        for name, key in dups.items():
            line = next((l for l in report.splitlines() if name in l), "")
            if key not in line:
                problems.append("%s: %s" % (name, key))
        extra = set(re.findall(r"app\d\d\.env", report)) - set(dups)
        if extra:
            problems.append("wrong files %s" % sorted(extra))
        if str(len(dups)) not in reply:
            problems.append("reply lacks %d" % len(dups))
        return problems

    return prompt, check


def make_sales(dir, seed):
    rnd = random.Random(seed)
    db = sqlite3.connect(os.path.join(dir, "shop.db"))
    db.executescript(
        "CREATE TABLE customers (id INTEGER PRIMARY KEY, name TEXT, region TEXT);"
        "CREATE TABLE orders (id INTEGER PRIMARY KEY, customer_id INTEGER REFERENCES customers(id), "
        "amount_cents INTEGER, status TEXT, created_at TEXT);"
    )
    regions = ["north", "south", "east", "west"]
    first = ["Ana", "Binh", "Chen", "Dara", "Eli", "Fai", "Gus", "Hoa", "Ivo", "Jun", "Kai", "Lan"]
    for i in range(1, 201):
        db.execute("INSERT INTO customers VALUES (?, ?, ?)", (i, "%s %03d" % (rnd.choice(first), i), rnd.choice(regions)))
    for i in range(1, 4001):
        month = rnd.randint(1, 12)
        status = rnd.choice(["paid"] * 8 + ["refunded", "cancelled"])
        db.execute(
            "INSERT INTO orders VALUES (?, ?, ?, ?, ?)",
            (i, rnd.randint(1, 200), rnd.randint(500, 90000), status, "2026-%02d-%02dT10:00:00Z" % (month, rnd.randint(1, 28))),
        )
    db.commit()
    rows = db.execute(
        "SELECT c.region, c.name, SUM(o.amount_cents) FROM orders o JOIN customers c ON c.id = o.customer_id "
        "WHERE o.status = 'paid' AND o.created_at >= '2026-07-01' AND o.created_at < '2026-10-01' "
        "GROUP BY c.region, c.id ORDER BY c.region, 3 DESC"
    ).fetchall()
    db.close()
    totals, top = {}, {}
    for region, name, cents in rows:
        totals[region] = totals.get(region, 0) + cents
        top.setdefault(region, name)
    best = max(totals, key=totals.get)
    prompt = (
        "The SQLite database (connector db) holds customers and orders of a shop; amounts are in cents. "
        "For July to September 2026, counting paid orders only, find each region's revenue and the customer "
        "with the most revenue in that region. Write %s/sales.md with one line per region: region, revenue in "
        "dollars with two decimals, and the top customer's name. Then reply with the region that has the most "
        "revenue." % dir
    )

    def check(reply):
        report = read(os.path.join(dir, "sales.md"))
        problems = []
        for region in regions:
            line = next((l for l in report.splitlines() if region in l.lower()), "")
            dollars = "%.2f" % (totals[region] / 100)
            if top[region] not in line:
                problems.append("%s: top %s" % (region, top[region]))
            if dollars not in line.replace(",", ""):
                problems.append("%s: revenue %s" % (region, dollars))
        if best not in reply.lower():
            problems.append("reply lacks %s" % best)
        return problems

    return prompt, check


def make_bulkedit(dir, seed, n=60):
    rnd = random.Random(seed)
    svc = os.path.join(dir, "services")
    os.makedirs(svc)
    want = {}
    for i in range(n):
        name = "svc%02d.json" % i
        doc = {"name": "svc%02d" % i, "replicas": rnd.randint(1, 5), "image": "registry/svc%02d:%d" % (i, rnd.randint(1, 40))}
        if rnd.random() < 0.65:
            doc["timeout"] = rnd.randint(1, 120)
        if rnd.random() < 0.3:
            doc["retry"] = {"count": rnd.randint(1, 5)}
        with open(os.path.join(svc, name), "w") as f:
            json.dump(doc, f, indent=2)
        after = dict(doc)
        if "timeout" in after:
            after["timeoutMs"] = after.pop("timeout") * 1000
        want[name] = after
    changed = sum(1 for name in want if "timeoutMs" in want[name])
    prompt = (
        "In every JSON file in %s/services that has a \"timeout\" field (in seconds), replace it with "
        "\"timeoutMs\" holding the same time in milliseconds. Leave the other fields as they are and keep the "
        "files valid JSON. Then reply with the number of files you changed." % dir
    )

    def check(reply):
        problems = []
        for name, after in want.items():
            try:
                got = json.loads(read(os.path.join(svc, name)))
            except ValueError:
                problems.append(name + ": not JSON")
                continue
            if got != after:
                problems.append(name)
        if str(changed) not in reply:
            problems.append("reply lacks %d" % changed)
        return problems

    return prompt, check


def make_deps_again(dir, seed):
    # The first task again on other data: the case the snippet miner (P3)
    # will serve from a snippet.
    return make_deps(dir, seed + 1000, n=150)


TASKS = {
    "deps": make_deps,
    "dupkeys": make_dupkeys,
    "sales": make_sales,
    "bulkedit": make_bulkedit,
    "deps-again": make_deps_again,
}


def read(path):
    try:
        with open(path) as f:
            return f.read()
    except OSError:
        return ""


def servers(dir):
    return {
        "fs": {"command": FS_SERVER[0], "args": FS_SERVER[1:] + [dir]},
        "db": {"command": sys.executable, "args": [os.path.join(HERE, "sqlite_mcp.py"), os.path.join(dir, "shop.db")]},
    }


def mcp_config(config, dir, orvex, home):
    if config == "direct":
        return {"mcpServers": servers(dir)}, "mcp__fs__*,mcp__db__*"
    # The direct configuration lets every tool run without asking; so does
    # this one, or writes would wait for a person who is not there.
    with open(os.path.join(home, "config.json"), "w") as f:
        json.dump({"mcpServers": servers(dir), "rules": [{"tool": "*", "decision": "allow"}]}, f)
    env = {"CASTWORK_HOME": home}
    return {"mcpServers": {"cast": {"command": orvex, "args": ["cast", "mcp"], "env": env}}}, "mcp__cast__*"


def claude(prompt, cfg, allow, cwd, timeout):
    path = os.path.join(cwd, "mcp.json")
    with open(path, "w") as f:
        json.dump(cfg, f)
    began = time.time()
    p = subprocess.run(
        ["claude", "-p", prompt, "--output-format", "json", "--mcp-config", path, "--strict-mcp-config",
         "--tools", "", "--allowedTools", allow, "--no-session-persistence"],
        cwd=cwd, capture_output=True, text=True, timeout=timeout,
    )
    try:
        out = json.loads(p.stdout)
    except ValueError:
        out = {"is_error": True, "result": (p.stdout + p.stderr)[-2000:]}
    out["wall_s"] = round(time.time() - began, 1)
    return out


def castwork_stats(home):
    path = os.path.join(home, "castwork.db")
    if not os.path.exists(path):
        return {}
    db = sqlite3.connect(path)
    n, calls, tool, result = db.execute(
        "SELECT COUNT(*), COALESCE(SUM(calls), 0), COALESCE(SUM(tool_bytes), 0), COALESCE(SUM(result_bytes), 0) FROM executions"
    ).fetchone()
    errors = db.execute("SELECT COUNT(*) FROM executions WHERE status <> 'completed'").fetchone()[0]
    db.close()
    return {"codemode_runs": n, "codemode_errors": errors, "tool_calls": calls, "tool_bytes": tool, "result_bytes": result}


def usage(out):
    u = out.get("usage") or {}
    return {
        "turns": out.get("num_turns"),
        "input_tokens": u.get("input_tokens", 0) + u.get("cache_creation_input_tokens", 0) + u.get("cache_read_input_tokens", 0),
        "output_tokens": u.get("output_tokens", 0),
        "cost_usd": round(out.get("total_cost_usd", 0), 4),
        "seconds": out.get("wall_s"),
    }


def one(task, config, seed, args):
    work = tempfile.mkdtemp(prefix="castwork-%s-%s-" % (task, config), dir=args.work)
    data, home = os.path.join(work, "data"), os.path.join(work, "home")
    os.makedirs(data)
    os.makedirs(home)
    prompt, check = TASKS[task](data, seed)
    if not os.path.exists(os.path.join(data, "shop.db")):
        make_sales_db_placeholder(data)
    cfg, allow = mcp_config(config, data, args.orvex, home)
    out = claude(prompt, cfg, allow, work, args.timeout)
    reply = out.get("result") or ""
    problems = ["claude: " + reply[-300:]] if out.get("is_error") else check(reply)
    row = {"task": task, "config": config, "seed": seed, "ok": not problems, "problems": problems[:5]}
    row.update(usage(out))
    if config == "castwork":
        row.update(castwork_stats(home))
    if not args.keep:
        shutil.rmtree(work, ignore_errors=True)
    return row


def make_sales_db_placeholder(dir):
    # Every task has both servers, as an agent would; the db server needs a file.
    sqlite3.connect(os.path.join(dir, "shop.db")).close()


def context(args):
    """Measures what each configuration adds to the first request."""
    rows = []
    work = tempfile.mkdtemp(prefix="castwork-context-", dir=args.work)
    data, home = os.path.join(work, "data"), os.path.join(work, "home")
    os.makedirs(data)
    os.makedirs(home)
    make_sales_db_placeholder(data)
    base = None
    for config in ["none", "direct", "castwork"]:
        if config == "none":
            cfg, allow = {"mcpServers": {}}, ""
        else:
            cfg, allow = mcp_config(config, data, args.orvex, home)
        out = claude("Reply with the word OK and nothing else.", cfg, allow or "none", work, args.timeout)
        tokens = usage(out)["input_tokens"]
        if base is None:
            base = tokens
        rows.append({"config": config, "input_tokens": tokens, "added_by_mcp": tokens - base, "cost_usd": usage(out)["cost_usd"]})
        print(json.dumps(rows[-1]), flush=True)
    shutil.rmtree(work, ignore_errors=True)
    return rows


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--tasks", default=",".join(TASKS))
    ap.add_argument("--configs", default="direct,castwork")
    ap.add_argument("--runs", type=int, default=1, help="runs per task and configuration (3 for a report)")
    ap.add_argument("--orvex", help="orvex binary (default: go build into a temporary directory)")
    ap.add_argument("--work", help="directory for run data (default: the system temp directory)")
    ap.add_argument("--out", default="castwork-bench.jsonl", help="file to append one JSON line per run to")
    ap.add_argument("--timeout", type=int, default=900)
    ap.add_argument("--keep", action="store_true", help="keep the data of each run")
    ap.add_argument("--context", action="store_true", help="measure the initial context of each configuration only")
    args = ap.parse_args()
    if not shutil.which("claude"):
        sys.exit("claude (Claude Code) is not on PATH")
    if not args.orvex:
        args.orvex = os.path.join(tempfile.mkdtemp(prefix="castwork-bin-"), "orvex")
        subprocess.run(["go", "build", "-o", args.orvex, "./cmd/orvex"], cwd=ROOT, check=True)
    if args.context:
        context(args)
        return
    rows = []
    for task in args.tasks.split(","):
        if task not in TASKS:
            sys.exit("no task %s; tasks: %s" % (task, ", ".join(TASKS)))
        for run in range(args.runs):
            for config in args.configs.split(","):
                row = one(task, config, 1 + run, args)
                rows.append(row)
                print(json.dumps(row), flush=True)
                with open(args.out, "a") as f:
                    f.write(json.dumps(row) + "\n")
    summary(rows)


def summary(rows):
    print("\n| Task | Config | OK | Turns | Input tokens | Output tokens | Cost | Seconds | Tool calls |")
    print("|---|---|---|---|---|---|---|---|---|")
    groups = {}
    for r in rows:
        groups.setdefault((r["task"], r["config"]), []).append(r)
    for (task, config), rs in groups.items():
        mean = lambda k: sum(r.get(k) or 0 for r in rs) / len(rs)
        calls = "%.0f" % mean("tool_calls") if config == "castwork" else ""
        print("| %s | %s | %d/%d | %.1f | %s | %s | $%.3f | %.1f | %s |" % (
            task, config, sum(r["ok"] for r in rs), len(rs), mean("turns"),
            "{:,.0f}".format(mean("input_tokens")), "{:,.0f}".format(mean("output_tokens")),
            mean("cost_usd"), mean("seconds"), calls))


if __name__ == "__main__":
    main()
