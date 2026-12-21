class LeaseLost(Exception):
    """The engine took the job back: the lease expired, or the step went over
    its budget and the job was stopped with an incident. Stop the work, and do
    not report a result."""


class Parked(Exception):
    """gate(park=True) released the job until the action is decided. Let it
    propagate out of the handler: nothing is reported, and the job comes back
    with a new lease once a person decides."""


class BpmnError(Exception):
    """An outcome the model handles with an error event, such as a refused
    card. Raise it from a handler to leave the step by that event at once;
    any other exception is a failure and is retried."""

    def __init__(self, code, message="", output=None):
        super().__init__("%s: %s" % (code, message) if message else code)
        self.code, self.message, self.output = code, message, output or {}
