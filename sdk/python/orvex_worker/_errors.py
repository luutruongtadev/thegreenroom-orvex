class LeaseLost(Exception):
    """The engine took the job back: the lease expired, or the step went over
    its budget and the job was stopped with an incident. Stop the work, and do
    not report a result."""


class Parked(Exception):
    """gate(park=True) released the job until the action is decided. Let it
    propagate out of the handler: nothing is reported, and the job comes back
    with a new lease once a person decides."""
