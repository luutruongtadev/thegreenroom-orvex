class LeaseLost(Exception):
    """The engine took the job back: the lease expired, or the step went over
    its budget and the job was stopped with an incident. Stop the work, and do
    not report a result."""
