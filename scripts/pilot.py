"""Orvex preflight and bounded, read-only HTTP compiler smoke test."""
import argparse
import json
import math
import os
import platform
import re
import time
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from http.client import HTTPConnection, HTTPSConnection, HTTPException
from urllib.parse import urlsplit


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("mode", choices=["check", "preview"])
    parser.add_argument("--origin", default="http://127.0.0.1:8788")
    parser.add_argument("--tenant", default="demo")
    parser.add_argument("--dev", action="store_true", help="expect local unauthenticated engine")
    parser.add_argument("--requests", type=int, default=20)
    parser.add_argument("--concurrency", type=int, default=1)
    args = parser.parse_args()
    url = urlsplit(args.origin)
    if (url.scheme not in ("http", "https") or not url.hostname or url.username is not None
            or url.path not in ("", "/") or url.query or url.fragment
            or not re.fullmatch(r"[A-Za-z0-9_-]{1,64}", args.tenant)):
        parser.error("invalid origin or tenant")
    local = url.hostname in ("localhost", "127.0.0.1", "::1")
    if (args.dev or url.scheme == "http") and not local:
        parser.error("dev and cleartext are local only")
    if not 1 <= args.concurrency <= min(16, args.requests) or args.requests > 1000:
        parser.error("require 1 <= concurrency <= 16 and concurrency <= requests <= 1000")

    def call(path, body=None):
        client = HTTPSConnection if url.scheme == "https" else HTTPConnection
        conn = client(url.hostname, url.port, timeout=5)
        try:
            headers = {"Content-Type": "application/json"}
            if body and not args.dev and os.getenv("ORVEX_TOKEN"):
                headers["Authorization"] = "Bearer " + os.environ["ORVEX_TOKEN"]
            conn.request("POST" if body else "GET", path, body, headers)
            response = conn.getresponse()
            return response.status, response.read(65536)
        except (OSError, HTTPException) as exc:
            return type(exc).__name__, b""
        finally:
            conn.close()

    if args.mode == "check":
        ok = True
        for path, expected, body in [("/healthz", 200, b"ok"), ("/readyz", 200, b"ready"),
                                     ("/api/v1/tenants", 200 if args.dev else 401, None)]:
            status, data = call(path)
            passed = status == expected and (body is None or body == data)
            print(path, status, "PASS" if passed else "FAIL")
            ok &= passed
        return int(not ok)

    source = {"apiVersion": "orvex/v1", "kind": "Workflow", "metadata": {"id": "Review"},
              "spec": {"start": "Check", "steps": {"Check": {"type": "human", "next": "Done"},
                                                  "Done": {"type": "end"}}}}
    payload = json.dumps({"Format": ".json", "Source": json.dumps(source)}).encode()

    def preview(_):
        start = time.perf_counter()
        status, data = call("/api/v1/tenants/" + args.tenant + "/modeler/preview", payload)
        if status == 200:
            try:
                plan = json.loads(data)
                if plan["Process"] != "Review" or [s["ID"] for s in plan["Steps"]] != ["__start", "Check", "Done"]:
                    status = "wrong plan"
            except (ValueError, TypeError, KeyError):
                status = "invalid response"
        return str(status), (time.perf_counter() - start) * 1000

    warmup, _ = preview(0)
    if warmup != "200":
        raise SystemExit("warmup failed: " + warmup)
    with ThreadPoolExecutor(args.concurrency) as pool:
        start = time.perf_counter()
        results = list(pool.map(preview, range(args.requests)))
        elapsed = time.perf_counter() - start
    ms = sorted(t for code, t in results if code == "200")
    print(json.dumps(dict(workload="preview-review-json", client=platform.platform(),
                          origin=args.origin, warmup=1, requests=args.requests, concurrency=args.concurrency,
                          results=Counter(code for code, _ in results), successful_rps=round(len(ms)/elapsed, 2),
                          error_rate=1-len(ms)/args.requests,
                          latency_ms={f"p{q}": round(ms[math.ceil(q*len(ms)/100)-1], 3)
                                      for q in (50, 95, 99) if ms}), indent=2))
    return int(len(ms) != args.requests)


if __name__ == "__main__":
    raise SystemExit(main())
