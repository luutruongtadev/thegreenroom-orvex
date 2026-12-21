"""Tie OpenTelemetry spans to the job they were made in.

An agent that already traces with OpenTelemetry (LangGraph, CrewAI, OpenAI
Agents and others through their instrumentations) needs no ow.span calls:

    provider = TracerProvider()
    provider.add_span_processor(ow.JobSpanProcessor())
    provider.add_span_processor(BatchSpanProcessor(OTLPSpanExporter(
        endpoint="https://orvex.example.com/api/v1/tenants/acme/otlp/v1/traces",
        headers={"Authorization": "Bearer " + token})))

Add JobSpanProcessor first. It only sets attributes, so this module does not
import OpenTelemetry."""
from . import _context


class JobSpanProcessor:
    """Sets orvex.instance_id, orvex.step and orvex.revision on every span
    started while a job runs."""

    def on_start(self, span, parent_context=None):
        job = _context.current_job.get()
        if job is not None:
            for key, value in job.items():
                span.set_attribute(key, value)

    def on_end(self, span):
        pass

    # Newer SDKs call this before on_end.
    def _on_ending(self, span):
        pass

    def shutdown(self):
        pass

    def force_flush(self, timeout_millis=30000):
        return True
