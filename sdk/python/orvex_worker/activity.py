"""Activity reporting: what the agent did inside one job attempt."""
import contextlib
import functools
import inspect
import json
import threading
import time

import grpc
from google.protobuf import json_format, struct_pb2, timestamp_pb2

from . import _context
from ._errors import LeaseLost
from ._pb import worker_pb2 as pb

MODEL, TOOL, FILE, MEMORY, SUBAGENT, NOTE = "model", "tool", "file", "memory", "subagent", "note"
_MAX_PENDING = 2000


def _now():
    t = timestamp_pb2.Timestamp()
    t.GetCurrentTime()
    return t


def _value(v):
    """Any JSON-encodable Python value as a protobuf Value."""
    out = struct_pb2.Value()
    json_format.Parse(json.dumps(v, default=str), out)
    return out


class Span:
    """One agent activity. Safe from several threads. Use as a context
    manager: it ends with the error if the block raises."""

    def __init__(self, reporter, id, state):
        self._r, self.id, self._state, self._ended = reporter, id, state, False
        self._token = None

    def set(self, key, value):
        """Small metadata such as the model, a file path, read or write."""
        def change(a):
            a.attributes.fields[key].CopyFrom(_value(value))
        self._r.update(self, change)
        return self

    def usage(self, input_tokens=0, output_tokens=0, cost_micros=0):
        """Tokens and cost in millionths of the account currency."""
        def change(a):
            a.input_tokens, a.output_tokens, a.cost_micros = int(input_tokens), int(output_tokens), int(cost_micros)
        self._r.update(self, change)
        return self

    def record(self, input=None, output=None):
        """Attach input and output. The engine keeps them only with
        ORVEX_CAPTURE_AGENT_CONTENT=1."""
        def change(a):
            a.input.CopyFrom(_value(input))
            a.output.CopyFrom(_value(output))
        self._r.update(self, change)
        return self

    def end(self, error=None):
        """Finish the span, as an error when error is set. Later calls do nothing."""
        def change(a):
            a.status, a.error = ("error", str(error)) if error is not None else ("ok", "")
            a.finished.CopyFrom(_now())
        self._r.update(self, change, finish=True)

    def __enter__(self):
        self._token = _context.current_span.set(self)
        return self

    def __exit__(self, kind, exc, tb):
        if self._token is not None:
            _context.current_span.reset(self._token)
        self.end(exc if exc is not None else None)
        return False


class _NullSpan:
    """Stands in outside a job handler, so agent code also runs in tests."""
    id = ""

    def set(self, *a, **k): return self
    usage = record = set
    def end(self, error=None): pass
    def __enter__(self): return self
    def __exit__(self, *a): return False


def span(kind, name):
    """Report the start of an activity; the returned Span nests later
    activities under it. Without a running job it records nothing."""
    r = _context.reporter.get()
    if r is None:
        return _NullSpan()
    if r.lost.is_set():
        raise LeaseLost("job lease lost or step over budget")
    return r.start(_context.current_span.get(), kind, name)


def traced(kind=TOOL, name=None):
    """Decorator: wrap a sync or async function in a span."""
    def wrap(fn):
        label = name or fn.__name__
        if inspect.iscoroutinefunction(fn):
            @functools.wraps(fn)
            async def inner(*a, **k):
                with span(kind, label):
                    return await fn(*a, **k)
        else:
            @functools.wraps(fn)
            def inner(*a, **k):
                with span(kind, label):
                    return fn(*a, **k)
        return inner
    return wrap


class Reporter:
    """Batches the activities of one job attempt. Reporting never fails the
    job: errors are logged and the work goes on."""

    def __init__(self, stub, key, logf):
        self.stub, self.key, self.logf = stub, key, logf
        self.lock = threading.RLock()
        self.next, self.pending, self.disabled = 0, [], False
        self.lost = threading.Event()
        self.release = None  # gives the concurrency slot back while a person decides

    def start(self, parent, kind, name):
        with self.lock:
            self.next += 1
            a = pb.Activity(id="a%d" % self.next, kind=kind, name=str(name)[:200], status="running", started=_now())
            if parent is not None and getattr(parent, "id", ""):
                a.parent = parent.id
            s = Span(self, a.id, a)
            self._queue(a)
            return s

    def update(self, s, change, finish=False):
        with self.lock:
            if s._ended:
                return
            try:
                change(s._state)
            except Exception as e:  # unencodable attribute: keep the job going
                self.logf("orvex activity %s: %s" % (s.id, e))
                return
            if finish:
                s._ended = True
            self._queue(s._state)

    def _queue(self, a):
        if self.disabled:
            return
        snap = pb.Activity()
        snap.CopyFrom(a)
        for n, p in enumerate(self.pending):
            if p.id == a.id:
                self.pending[n] = snap
                return
        if len(self.pending) < _MAX_PENDING:
            self.pending.append(snap)

    def flush(self):
        while True:
            with self.lock:
                if self.disabled or not self.pending:
                    return
                batch = list(self.pending[:100])
            try:
                self.stub.ReportActivity(pb.ReportActivityRequest(job=self.key, activities=batch), timeout=20)
            except grpc.RpcError as e:
                with self.lock:
                    if e.code() == grpc.StatusCode.ABORTED:
                        # The engine took the job back: the lease is lost or
                        # the step went over its budget. Stop the agent.
                        self.lost.set()
                    if e.code() in (grpc.StatusCode.UNIMPLEMENTED, grpc.StatusCode.ABORTED,
                                    grpc.StatusCode.PERMISSION_DENIED, grpc.StatusCode.INVALID_ARGUMENT):
                        self.logf("orvex activity %s/%s: %s; no further activity is reported for this job"
                                  % (self.key.instance_id, self.key.step, e.code().name))
                        self.disabled, self.pending = True, []
                    else:
                        self.logf("orvex activity %s/%s: %s" % (self.key.instance_id, self.key.step, e.code().name))
                return
            with self.lock:
                sent = {a.id: a for a in batch}
                # Drop what was sent unless it changed meanwhile.
                self.pending = [p for p in self.pending if not (p.id in sent and p == sent[p.id])]

    def run(self, halt):
        """Flush every 0.5 s until halt is set, then once more."""
        while not halt.wait(0.5):
            self.flush()
        self.flush()
