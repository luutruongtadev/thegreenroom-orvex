"""Run jobs over gRPC."""
import asyncio
import contextvars
import inspect
import threading
from dataclasses import dataclass, field

import grpc
from google.protobuf import json_format, struct_pb2

from . import _context
from ._pb import worker_pb2 as pb, worker_pb2_grpc as pb_grpc
from ._errors import BpmnError, Parked
from .activity import Reporter

_TRANSIENT = {grpc.StatusCode.UNAVAILABLE, grpc.StatusCode.DEADLINE_EXCEEDED, grpc.StatusCode.RESOURCE_EXHAUSTED,
              grpc.StatusCode.ABORTED, grpc.StatusCode.INTERNAL, grpc.StatusCode.UNKNOWN}


@dataclass
class Options:
    tenant: str
    worker: str
    concurrency: int = 1      # most jobs at once, at most 32
    wait: float = 30          # long-poll seconds of each ActivateJobs call
    lease: float = 30         # seconds a job stays claimed between heartbeats, 5 to 3600
    heartbeat: float = 0      # renewal interval, default a third of lease
    logf: object = lambda msg: None


@dataclass
class Job:
    """One leased job. variables holds the mapped task inputs."""
    instance_id: str
    step: str
    process: str
    version: int
    business_key: str
    variables: dict
    idempotency_key: str       # stable across retries: deduplicate side effects with it
    failures: int
    max_attempts: int
    lost: threading.Event = field(default_factory=threading.Event)  # set when the lease is lost


def _plain(v):
    """Struct numbers are doubles: turn whole numbers back into int."""
    if isinstance(v, float) and v.is_integer() and abs(v) < 2 ** 53:
        return int(v)
    if isinstance(v, dict):
        return {k: _plain(x) for k, x in v.items()}
    if isinstance(v, list):
        return [_plain(x) for x in v]
    return v


class _Auth(grpc.UnaryUnaryClientInterceptor):
    def __init__(self, token):
        self.token = token

    def intercept_unary_unary(self, continuation, details, request):
        md = list(details.metadata or []) + [("authorization", "Bearer " + self.token)]
        return continuation(details._replace(metadata=md), request)


def connect(target, token="", tls=True):
    """A Worker stub for target such as "orvex.example.com:443". The bearer
    token needs tls; tls=False is for a local dev engine without auth."""
    channel = grpc.secure_channel(target, grpc.ssl_channel_credentials()) if tls else grpc.insecure_channel(target)
    if token:
        channel = grpc.intercept_channel(channel, _Auth(token))
    return pb_grpc.WorkerStub(channel)


def run(stub, o, handler, stop=None):
    """Activate and handle jobs until stop (a threading.Event) is set, then
    let jobs in progress finish. handler(job) returns the output dict, sync
    or async; raising fails the job, and the engine retries with backoff.
    Transient server errors are retried; others, such as a rejected token,
    are raised."""
    stop = stop or threading.Event()
    n = min(max(o.concurrency, 1), 32)
    slots = threading.BoundedSemaphore(n)
    running, backoff = [], 0.0
    while not stop.is_set():
        if not slots.acquire(timeout=0.5):
            continue
        free = 1
        while free < n and slots.acquire(blocking=False):
            free += 1
        try:
            res = stub.ActivateJobs(pb.ActivateJobsRequest(
                tenant=o.tenant, worker=o.worker, max_jobs=free, wait_seconds=int(o.wait),
                lease_seconds=int(o.lease)), timeout=o.wait + 10)
        except grpc.RpcError as e:
            for _ in range(free):
                slots.release()
            if stop.is_set():
                break
            if e.code() not in _TRANSIENT:
                raise
            backoff = min(max(2 * backoff, 0.5), 30)
            o.logf("orvex worker %s: activate: %s; retrying in %.1fs" % (o.worker, e.code().name, backoff))
            stop.wait(backoff)
            continue
        backoff = 0
        for _ in range(free - len(res.jobs)):
            slots.release()
        for j in res.jobs:
            t = threading.Thread(target=_handle, args=(stub, o, handler, j, slots), daemon=True)
            running = [x for x in running if x.is_alive()] + [t]
            t.start()
    for t in running:
        t.join()


def _once(fn):
    """fn that runs only the first time it is called."""
    lock, done = threading.Lock(), []

    def call():
        with lock:
            if done:
                return
            done.append(1)
        fn()
    return call


def _handle(stub, o, handler, j, slots):
    r = None
    try:
        key = pb.JobKey(tenant=o.tenant, instance_id=j.instance_id, step=j.step, revision=j.revision, lease=j.lease)
        job = Job(j.instance_id, j.step, j.process, j.version, j.business_key,
                  _plain(json_format.MessageToDict(j.variables)), j.idempotency_key, j.failures, j.max_attempts)
        r = Reporter(stub, key, o.logf)
        r.lost = job.lost
        r.release = _once(slots.release)
        done, halt = threading.Event(), threading.Event()

        def beat():
            every = o.heartbeat or o.lease / 3
            while not done.wait(every):
                try:
                    stub.Heartbeat(pb.HeartbeatRequest(job=key), timeout=20)
                except grpc.RpcError as e:
                    if done.is_set():
                        return
                    o.logf("orvex worker %s: heartbeat %s/%s: %s" % (o.worker, j.instance_id, j.step, e.code().name))
                    if e.code() == grpc.StatusCode.ABORTED:
                        job.lost.set()  # a lost lease cannot come back
                        return

        threads = [threading.Thread(target=beat, daemon=True), threading.Thread(target=r.run, args=(halt,), daemon=True)]
        for t in threads:
            t.start()
        out, err = None, None
        ctx = contextvars.copy_context()

        def call():
            _context.reporter.set(r)
            _context.current_span.set(None)
            _context.current_job.set({"orvex.instance_id": j.instance_id, "orvex.step": j.step, "orvex.revision": j.revision})
            if inspect.iscoroutinefunction(handler):
                return asyncio.run(handler(job))
            return handler(job)

        try:
            out = ctx.run(call)
        except BaseException as e:  # a failed handler fails the job, whatever it raised
            err = e
        halt.set()
        threads[1].join()
        done.set()
        threads[0].join()
        if job.lost.is_set() or isinstance(err, Parked):
            return
        try:
            if isinstance(err, BpmnError):
                s = struct_pb2.Struct()
                json_format.ParseDict(err.output, s)
                stub.ThrowError(pb.ThrowErrorRequest(job=key, code=err.code, message=err.message[:4096], output=s), timeout=10)
            elif err is not None:
                stub.FailJob(pb.FailJobRequest(job=key, reason=("%s: %s" % (type(err).__name__, err))[:1000]), timeout=10)
            else:
                s = struct_pb2.Struct()
                json_format.ParseDict(out or {}, s)
                stub.CompleteJob(pb.CompleteJobRequest(job=key, output=s), timeout=10)
        except (grpc.RpcError, ValueError, TypeError) as e:
            o.logf("orvex worker %s: report %s/%s: %s" % (o.worker, j.instance_id, j.step, e))
    finally:
        (r.release if r is not None else slots.release)()
