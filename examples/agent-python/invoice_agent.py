"""A LangGraph agent whose side effects go through the Orvex action gate.

It handles the "invoice-agent" task of examples/agent-invoice.yaml. LangGraph
decides what to do next; Orvex decides what the agent may do, records every
step, and asks an accountant before a large entry is booked. The model is
faked so the example runs without an API key: replace plan() with your own.

    pip install grpcio protobuf langgraph langchain-core
    ORVEX_DEV=1 ./orvex engine                              # terminal 1
    PYTHONPATH=sdk/python python3 examples/agent-python/invoice_agent.py   # terminal 2
"""
import os
import random
import signal
import sys
import threading
import time
from typing import TypedDict

from langchain_core.tools import tool
from langgraph.graph import END, START, StateGraph

import orvex_worker as ow


class State(TypedDict):
    invoice: str
    amount: int
    booked: bool


# The one line that matters: gate the tool, then hand it to LangGraph as usual.
@tool
@ow.gated()
def post_journal_entry(amount: int, invoice: str) -> str:
    """Book a journal entry for an invoice."""
    time.sleep(0.3)
    return "JE-" + invoice


@ow.traced(ow.TOOL)
def lookup_purchase_order(po: str) -> dict:
    time.sleep(0.4)
    return {"po": po, "ok": True}


def plan(state: State) -> dict:
    with ow.span(ow.MODEL, "plan") as m:
        m.set("model", "demo-model")
        time.sleep(0.5)
        m.usage(1500, 60, 5400)
    return {"amount": 5_000_000 + random.randrange(40) * 1_000_000}


def read(state: State) -> dict:
    with ow.span(ow.FILE, state["invoice"]) as f:
        f.set("mode", "read")
        time.sleep(0.3)
    lookup_purchase_order("PO-881")
    return {}


def book(state: State) -> dict:
    try:
        post_journal_entry.invoke({"amount": state["amount"], "invoice": state["invoice"]})
    except ow.Denied:
        # A denial or rejection is an outcome of the step, not a failure.
        return {"booked": False}
    return {"booked": True}


graph = StateGraph(State)
graph.add_node("plan", plan)
graph.add_node("read", read)
graph.add_node("book", book)
graph.add_edge(START, "plan")
graph.add_edge("plan", "read")
graph.add_edge("read", "book")
graph.add_edge("book", END)
agent = graph.compile()


def handle(job: ow.Job) -> dict:
    final = agent.invoke({"invoice": job.variables.get("invoice") or "invoice.pdf", "amount": 0, "booked": False})
    return {"amount": final["amount"], "booked": final["booked"]}


if __name__ == "__main__":
    stop = threading.Event()
    signal.signal(signal.SIGINT, lambda *_: stop.set())
    signal.signal(signal.SIGTERM, lambda *_: stop.set())
    tls = bool(os.environ.get("ORVEX_TOKEN"))
    stub = ow.connect(os.environ.get("ORVEX_ADDR", "127.0.0.1:8789"), os.environ.get("ORVEX_TOKEN", ""), tls=tls)
    print("invoice agent waiting for jobs", file=sys.stderr)
    ow.run(stub, ow.Options(os.environ.get("ORVEX_TENANT", "demo"), "invoice-agent", concurrency=4, lease=60,
                            logf=lambda m: print(m, file=sys.stderr)), handle, stop)
