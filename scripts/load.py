"""Bounded open-loop durable start/complete benchmark for disposable tenants."""
import argparse
import json
import math
import os
from pathlib import Path
import sys
import time
import uuid
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from threading import BoundedSemaphore
from urllib.parse import urlsplit

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "sdk/python"))
from orvex import Orvex

MODEL = """apiVersion: orvex/v1
kind: Workflow
metadata: {id: LoadApproval}
spec:
  variables: {payload: string, approved: bool}
  start: Check
  steps:
    Check: {type: human, next: Done}
    Done: {type: end}
"""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--origin", default="http://127.0.0.1:8788")
    parser.add_argument("--tenant", default="demo")
    parser.add_argument("--count", type=int, default=5)
    parser.add_argument("--rate", type=int, default=2, help="scheduled starts per second")
    parser.add_argument("--concurrency", type=int, default=2)
    parser.add_argument("--disposable", required=True, action="store_true")
    args = parser.parse_args()
    url = urlsplit(args.origin)
    local = url.hostname in ("localhost", "127.0.0.1", "::1")
    if not local and (url.scheme != "https" or not os.getenv("ORVEX_TOKEN") or args.tenant == "demo"):
        parser.error("remote runs require HTTPS, ORVEX_TOKEN and a dedicated tenant")
    if not (1 <= args.count <= 100000 and 1 <= args.rate <= 500 and 1 <= args.concurrency <= 128):
        parser.error("count 1–100000, rate 1–500, concurrency 1–128")

    def client():
        return Orvex(args.origin, args.tenant, lambda: os.getenv("ORVEX_TOKEN", ""))

    version = client().deploy(".yaml", MODEL)
    run = uuid.uuid4().hex
    slots = BoundedSemaphore(args.concurrency)
    clock = time.monotonic

    def execute(index, scheduled):
        key = f"{run}-{index}"
        row = dict(key=key, lag_ms=round((clock()-scheduled)*1000, 3))
        try:
            api = client()
            start = clock()
            active = api._call("/instances", dict(version, BusinessKey=key,
                                                   Variables={"payload": "x"*1024}))
            row["start_ms"] = round((clock()-start)*1000, 3)
            row["id"] = active["ID"]
            done = api.complete(active, {"approved": True})
            row["end_to_end_ms"] = round((clock()-scheduled)*1000, 3)
            if done["Status"] != "completed":
                raise ValueError("incomplete")
            row["status"] = "ack"
        except Exception as exc:
            row["status"] = str(getattr(exc, "code", type(exc).__name__))
        finally:
            slots.release()
        return row

    with ThreadPoolExecutor(args.concurrency) as pool:
        start = clock()
        pending = []
        dropped = 0
        for n in range(args.count):
            scheduled = start + n / args.rate
            time.sleep(max(0, scheduled-clock()))
            if slots.acquire(blocking=False):
                pending.append(pool.submit(execute, n, scheduled))
            else:
                dropped += 1
        rows = [future.result() for future in pending]
        elapsed = clock()-start

    # Reconcile outside the timed window. No retries or writes on failed rows.
    api = client()
    for row in rows:
        if row["status"] != "ack":
            continue
        try:
            history = api._call("/instances/" + row["id"] + "/history")
            last = history[-1]
            if ([v["Revision"] for v in history] != [1, 2] or last["BusinessKey"] != row["key"]
                    or last["Version"] != version["Version"] or last["Status"] != "completed"
                    or last["Variables"].get("approved") is not True):
                row["status"] = "mismatch"
            else:
                row["status"] = "verified"
        except Exception as exc:
            row["status"] = "history_" + str(getattr(exc, "code", type(exc).__name__))

    verified = [r for r in rows if r["status"] == "verified"]
    def percentiles(field):
        values = sorted(row[field] for row in verified)
        return {f"p{p}": values[math.ceil(len(values)*p/100)-1] for p in (50, 95, 99) if values}
    print(json.dumps(dict(run=run, version=version, scheduled=args.count, rate=args.rate,
                          concurrency=args.concurrency, dropped=dropped,
                          outcomes=Counter(row["status"] for row in rows),
                          verified_per_second=round(len(verified)/elapsed, 2),
                          percentiles_ms={k: percentiles(k) for k in ("lag_ms", "start_ms", "end_to_end_ms")},
                          rows=rows), indent=2))
    return int(len(verified) != args.count)


if __name__ == "__main__":
    raise SystemExit(main())
