"""The adapters import on their own: neither needs the other, or `bench_test`, loaded first."""

import subprocess
import sys

import pytest


@pytest.mark.parametrize("module", ["git_adapter", "labgrid_adapter"])
def test_an_adapter_imports_first_in_a_fresh_interpreter(module):
    done = subprocess.run(
        [sys.executable, "-c", f"import wisebench.{module}"], capture_output=True, text=True
    )

    assert done.returncode == 0, done.stderr
