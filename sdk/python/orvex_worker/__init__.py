"""Orvex worker SDK for Python 3.10+: run jobs over gRPC, report what an
agent does, and ask the action gate before side effects.

    import grpc, orvex_worker as ow

    def handle(job):
        with ow.span("tool", "lookup_po") as s:
            s.set("po", job.variables["po"])
        ow.gate("post_journal_entry", {"amount": 9_000_000})
        return {"booked": True}

    ow.run(ow.connect("orvex.example.com:443", token), ow.Options("acme", "invoice-agent"), handle)
"""
from .activity import Span, span, traced, MODEL, TOOL, FILE, MEMORY, SUBAGENT, NOTE
from ._errors import BpmnError, LeaseLost, Parked
from .gate import Decision, Denied, gate, agate, gated
from .otel import JobSpanProcessor
from .worker import Job, Options, connect, run

__all__ = [
    "Span", "span", "traced", "MODEL", "TOOL", "FILE", "MEMORY", "SUBAGENT", "NOTE",
    "BpmnError", "Decision", "Denied", "LeaseLost", "Parked", "gate", "agate", "gated", "Job", "JobSpanProcessor", "Options", "connect", "run",
]
