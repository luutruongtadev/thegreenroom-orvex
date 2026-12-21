"""Per-job state carried in contextvars, so it follows threads started with
contextvars.copy_context and asyncio tasks."""
import contextvars

reporter = contextvars.ContextVar("orvex_reporter", default=None)
current_span = contextvars.ContextVar("orvex_span", default=None)
current_job = contextvars.ContextVar("orvex_job", default=None)
