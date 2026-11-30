"""The two ways a run fails: the bench's own fault, and the candidate's."""


class BenchFailure(Exception):
    """A failure that is this runner's own.

    A precondition hook, pytest faulting, or a fixture erroring during setup or teardown.
    """


class CandidateFailure(Exception):
    """A failure that is the candidate's: a `build`/`bundle` hook, or a test's own call failing."""
