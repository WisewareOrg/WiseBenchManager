"""One suite of the layer mock: its test logs the suite's step and does what the control file says.

`LayerMock` copies this file into each suite's folder, whose name is the step's.
"""

import runpy
from pathlib import Path

import pytest

import wisebench.fixtures.plugin

HERE = Path(__file__).resolve()
record = runpy.run_path(str(HERE.parents[1] / "tools" / "step.py"))["record"]


def test_step(request, bench_image):
    outcome = record(
        HERE.parent.name,
        request.config.invocation_params.args,
        wisebench.fixtures.plugin.__file__,
        bench_image,
    )
    if outcome == "fault":
        pytest.exit("mock fault", returncode=3)
    assert outcome == "pass"
