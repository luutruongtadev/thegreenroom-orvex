"""Tests of orvex_worker against an in-process fake of the Worker service.
Run: python3 -m pytest sdk/python/test_worker.py"""
import asyncio
import threading
from concurrent import futures

import grpc
import pytest

import orvex_worker as ow
from orvex_worker._pb import worker_pb2 as pb, worker_pb2_grpc as pb_grpc


class Fake(pb_grpc.WorkerServicer):
    def __init__(self, jobs):
        self.jobs, self.activities, self.done, self.failed = list(jobs), {}, [], []
        self.waits, self.requests = {}, []
        self.finished = threading.Event()

    def ActivateJobs(self, req, ctx):
        if self.jobs:
            return pb.ActivateJobsResponse(jobs=[self.jobs.pop(0)])
        threading.Event().wait(0.05)
        return pb.ActivateJobsResponse()

    def Heartbeat(self, req, ctx):
        return pb.HeartbeatResponse()

    def ReportActivity(self, req, ctx):
        if getattr(self, "abort_reports", False):
            ctx.abort(grpc.StatusCode.ABORTED, "budget exceeded: cost 2.31 of 2.00")
        for a in req.activities:
            self.activities[a.id] = a
        return pb.ReportActivityResponse(accepted=len(req.activities))

    def RequestAction(self, req, ctx):
        self.requests.append(req)
        s = {"delete_all": "denied", "big": "pending"}.get(req.tool, "allowed")
        return pb.ActionResult(key=req.key, status=s, reason="rule", rule=0 if s != "allowed" else 1)

    def WaitAction(self, req, ctx):
        self.waits[req.key] = self.waits.get(req.key, 0) + 1
        if self.waits[req.key] < 2:
            return pb.ActionResult(key=req.key, status="pending")
        return pb.ActionResult(key=req.key, status="approved", decider="ann", note="ok")

    def CompleteJob(self, req, ctx):
        self.done.append(dict(req.output.fields.items()))
        self.finished.set()
        return pb.JobResult(status="completed")

    def FailJob(self, req, ctx):
        self.failed.append(req.reason)
        self.finished.set()
        return pb.JobResult(status="retry")


def job(**vars):
    j = pb.Job(instance_id="i1", step="S", revision=1, lease="L", process="P", version=3, business_key="k",
               idempotency_key="t/i1/S")
    j.variables.update(vars)
    return j


def serve(fake):
    server = grpc.server(futures.ThreadPoolExecutor(8))
    pb_grpc.add_WorkerServicer_to_server(fake, server)
    port = server.add_insecure_port("127.0.0.1:0")
    server.start()
    return server, ow.connect("127.0.0.1:%d" % port, tls=False)


def run_one(fake, handler, **vars):
    fake.jobs.append(job(**vars))
    server, stub = serve(fake)
    stop = threading.Event()
    t = threading.Thread(target=ow.run, args=(stub, ow.Options("t", "w", wait=0.1, lease=30), handler, stop))
    t.start()
    assert fake.finished.wait(10)
    stop.set()
    t.join(5)
    server.stop(0)


def test_gate_spans_and_output():
    fake = Fake([])
    seen = {}

    @ow.gated()
    def post(amount, invoice="x"):
        return "JE-1"

    def handler(j):
        seen.update(j.variables)
        with ow.span(ow.SUBAGENT, "sub"):
            post(5, invoice="a.pdf")
            with pytest.raises(ow.Denied):
                ow.gate("delete_all", {})
        d = ow.gate("big", {"amount": 99})
        assert d.status == "approved" and d.decider == "ann"
        return {"booked": True, "n": 7}

    run_one(fake, handler, amount=38000000, name="a")
    assert seen == {"amount": 38000000, "name": "a"} and isinstance(seen["amount"], int)
    assert fake.done[0]["booked"].bool_value is True
    by = {a.name: a for a in fake.activities.values()}
    assert by["sub"].status == "ok" and by["post"].parent == by["sub"].id
    assert by["post"].status == "ok" and by["post"].output.string_value == "JE-1"
    assert by["post"].input.struct_value.fields["amount"].number_value == 5
    # Gate called under the tool span names it, so the decision nests there.
    assert fake.requests[0].activity == by["post"].id and fake.requests[0].tool == "post"
    assert fake.requests[1].tool == "delete_all"
    assert fake.waits  # pending went through WaitAction


def test_denied_fails_the_job_when_unhandled():
    fake = Fake([])

    def handler(j):
        ow.gate("delete_all", {})

    run_one(fake, handler)
    assert fake.failed and "Denied" in fake.failed[0] and "delete_all" in fake.failed[0]


def test_same_action_same_key():
    fake = Fake([])

    def handler(j):
        ow.gate("post", {"a": 1, "b": 2})
        ow.gate("post", {"b": 2, "a": 1})
        ow.gate("post", {"a": 1, "b": 3})
        return {}

    run_one(fake, handler)
    k = [r.key for r in fake.requests]
    assert k[0] == k[1] != k[2]


def test_gate_outside_a_job_fails_closed():
    with pytest.raises(ow.Denied):
        ow.gate("post", {})
    with ow.span(ow.TOOL, "x") as s:  # no-op outside a job
        s.set("a", 1).usage(1, 2, 3).record(1, 2)


def test_async_handler_and_agate():
    fake = Fake([])

    @ow.gated("post")
    async def post(amount):
        return amount

    async def handler(j):
        await post(3)
        d = await ow.agate("big", {})
        return {"status": d.status}

    run_one(fake, handler)
    assert fake.done[0]["status"].string_value == "approved"
    assert any(a.name == "post" and a.status == "ok" for a in fake.activities.values())


def test_error_span_marks_exception():
    fake = Fake([])

    def handler(j):
        with pytest.raises(ValueError):
            with ow.span(ow.TOOL, "flaky"):
                raise ValueError("boom")
        return {}

    run_one(fake, handler)
    a = next(a for a in fake.activities.values() if a.name == "flaky")
    assert a.status == "error" and a.error == "boom"


def test_budget_abort_stops_the_agent():
    """ABORTED from the engine (lease lost, or step over budget) stops new
    spans and gates, and no result is reported for the job."""
    fake = Fake([])
    fake.abort_reports = True
    stopped = threading.Event()
    calls = []

    def handler(j):
        try:
            for n in range(200):
                with ow.span(ow.TOOL, "loop"):
                    calls.append(n)
                    threading.Event().wait(0.05)
        except ow.LeaseLost:
            stopped.set()
            raise
        return {"never": True}

    fake.jobs.append(job())
    server, stub = serve(fake)
    stop = threading.Event()
    t = threading.Thread(target=ow.run, args=(stub, ow.Options("t", "w", wait=0.1, lease=30), handler, stop))
    t.start()
    assert stopped.wait(10), "agent kept running after the engine aborted"
    stop.set()
    t.join(10)
    server.stop(0)
    assert len(calls) < 100
    assert not fake.done and not fake.failed
