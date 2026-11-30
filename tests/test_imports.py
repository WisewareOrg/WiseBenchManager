"""An adapter imports without `bench_test`: the cycle between them stays cut."""

import subprocess
import sys

import pytest


@pytest.mark.parametrize("module", ["git_adapter", "labgrid_adapter"])
def test_an_adapter_does_not_import_bench_test(module):
    code = (
        f"import sys, wisebench.{module}; "
        "assert 'wisebench.bench_test' not in sys.modules, sorted(sys.modules)"
    )

    done = subprocess.run([sys.executable, "-c", code], capture_output=True, text=True)

    assert done.returncode == 0, done.stderr
