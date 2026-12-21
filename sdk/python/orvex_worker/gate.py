"""The action gate: ask Orvex before a tool with side effects."""
import asyncio
import functools
import hashlib
import inspect
import json
import time
from dataclasses import dataclass

import grpc
from google.protobuf import json_format, struct_pb2

from . import _context
from ._pb import worker_pb2 as pb
from ._errors import LeaseLost, Parked
from .activity import TOOL, span


class Denied(Exception):
    """The action rules or an approver did not permit the action. Do not take it."""

    def __init__(self, message, decision=None):
        super().__init__(message)
        self.decision = decision


@dataclass
class Decision:
    status: str      # allowed, denied, approved or rejected
    reason: str = ""
    rule: int = -1   # index of the deciding rule, -1 when none matched
    decider: str = ""
    note: str = ""


_TRANSIENT = {grpc.StatusCode.UNAVAILABLE, grpc.StatusCode.DEADLINE_EXCEEDED, grpc.StatusCode.RESOURCE_EXHAUSTED,
              grpc.StatusCode.INTERNAL, grpc.StatusCode.UNKNOWN}


def _json(v):
    return json.dumps(v, sort_keys=True, separators=(",", ":"), default=str)


def gate(tool, args=None, *, timeout=None, park=False):
    """Ask whether the agent may call tool with args, under the action rules
    of the job's step, and wait while a person decides. Call it right before
    an action with side effects and act only when it returns:

        ow.gate("transfer_money", {"amount": n})   # raises Denied otherwise
        transfer(n)

    The decision is keyed by tool and args, so a retried job asking for the
    same action gets the same decision instead of a second approval. Outside
    a job handler it fails closed with Denied. timeout (seconds) bounds the
    wait for a person; without it the wait lasts while the lease is held.

    While it waits for a person the job stops counting against
    Options.concurrency. With park=True it instead releases the job and
    raises Parked: nothing is held, but the handler runs again from its start
    once the action is decided, and gate then returns the decision at once.
    Use it only when the agent can be run again up to this point.
    """
    r = _context.reporter.get()
    if r is None:
        raise Denied("orvex: gate needs a job handler of orvex_worker.run: action not permitted",
                     Decision("denied"))
    args = args or {}
    canon = _json(args)
    key = tool + ":" + hashlib.sha256((tool + "\0" + canon).encode()).hexdigest()[:16]
    s = struct_pb2.Struct()
    json_format.Parse(canon, s)
    req = pb.RequestActionRequest(job=r.key, key=key, tool=tool, args=s)
    sp = _context.current_span.get()
    if sp is not None and sp.id:
        req.activity = sp.id
        r.flush()  # the decision is placed beneath the span once it exists
    deadline = None if timeout is None else time.monotonic() + timeout
    res = _call(r, lambda: r.stub.RequestAction(req, timeout=40), deadline)
    if res.status == "pending":
        if park:
            r.flush()  # report what the agent did before the lease goes
            try:
                r.stub.ParkJob(pb.ParkJobRequest(job=r.key, key=key), timeout=20)
            except grpc.RpcError as e:
                # ABORTED: decided meanwhile, or the lease is lost. Waiting finds out.
                if e.code() != grpc.StatusCode.ABORTED:
                    raise
            else:
                with r.lock:
                    r.disabled, r.pending = True, []  # the lease is gone
                r.lost.set()
                raise Parked("job parked until %s is decided" % tool)
        elif r.release is not None:
            r.release()
    while res.status == "pending":
        wait = pb.WaitActionRequest(job=r.key, key=key, wait_seconds=25)
        res = _call(r, lambda: r.stub.WaitAction(wait, timeout=40), deadline)
    d = Decision(res.status, res.reason, res.rule, res.decider, res.note)
    if d.status not in ("allowed", "approved"):
        why = (d.decider + ": " + d.note) if d.note else d.reason
        raise Denied("orvex: action not permitted: %s %s (%s)" % (tool, d.status, why), d)
    return d


def _call(r, fn, deadline):
    backoff = 0.5
    while True:
        if r.lost.is_set():
            raise LeaseLost("job lease lost")
        if deadline is not None and time.monotonic() >= deadline:
            raise TimeoutError("no decision before the timeout")
        try:
            return fn()
        except grpc.RpcError as e:
            if e.code() == grpc.StatusCode.ABORTED:
                r.lost.set()
                raise LeaseLost("job lease lost") from e
            if e.code() not in _TRANSIENT:
                raise
        r.lost.wait(backoff)
        backoff = min(backoff * 2, 10)


async def agate(tool, args=None, *, timeout=None, park=False):
    """gate for async code: waits in a thread so the event loop keeps running."""
    return await asyncio.to_thread(gate, tool, args, timeout=timeout, park=park)


def gated(tool=None, args=None, kind=TOOL, park=False):
    """Decorator: ask the gate before the function runs, inside a span.

        @gated()                       # tool name = function name, args = its arguments
        def post_journal_entry(amount: int): ...

        @gated("send_email", args=lambda to, body: {"to": to})   # choose what the rules see
        def send(to, body): ...

    Denied is raised, and the function not called, unless the action is
    allowed or approved. Works on sync and async functions, so it goes
    under a LangChain/LangGraph @tool.
    """
    def wrap(fn):
        name = tool or fn.__name__
        sig = inspect.signature(fn)

        def arguments(a, k):
            if args is not None:
                return args(*a, **k)
            b = sig.bind(*a, **k)
            b.apply_defaults()
            return {n: v for n, v in b.arguments.items() if n not in ("self", "cls")}

        if inspect.iscoroutinefunction(fn):
            @functools.wraps(fn)
            async def inner(*a, **k):
                shown = arguments(a, k)
                with span(kind, name) as sp:
                    await agate(name, shown, park=park)
                    result = await fn(*a, **k)
                    sp.record(shown, result)
                    return result
        else:
            @functools.wraps(fn)
            def inner(*a, **k):
                shown = arguments(a, k)
                with span(kind, name) as sp:
                    gate(name, shown, park=park)
                    result = fn(*a, **k)
                    sp.record(shown, result)
                    return result
        return inner
    return wrap
