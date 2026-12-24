"""The wheel a layer installs ships the package and none of the unit tests beside its modules."""

import os
import subprocess
import zipfile
from pathlib import Path

import pytest

from tests.bench_host import LayerProject

ROOT = Path(__file__).resolve().parents[1]


class TestTheWheel:
    """ADR 0007 rev 1: `wisebench`'s wheel, as a layer's `uv sync` builds it from the path source."""

    @pytest.fixture(autouse=True)
    def _wheel(self, tmp_path: Path, layer_project: LayerProject) -> None:
        """Build the wheel offline from the worker's uv cache, into `tmp_path/dist`.

        Args:
            tmp_path: The test's own temporary directory.
            layer_project: The session's locked project, whose uv cache is read.
        """
        build = subprocess.run(
            ["mise", "exec", "--", "uv", "build", "--wheel", "--out-dir", "dist", str(ROOT)],
            cwd=tmp_path,
            env={**os.environ, "UV_CACHE_DIR": str(layer_project.cache), "UV_OFFLINE": "1"},
            capture_output=True,
            text=True,
        )
        assert build.returncode == 0, f"the wheel builds: {build.stderr}"
        wheels = list((tmp_path / "dist").glob("*.whl"))
        assert len(wheels) == 1, f"one wheel is built: {wheels}"
        (self.wheel,) = wheels

    def test_the_wheel_holds_the_package_and_no_test_file(self) -> None:
        """The wheel lists `wisebench/cli.py` and no `*_test.py`."""
        names = zipfile.ZipFile(self.wheel).namelist()

        assert "wisebench/cli.py" in names, f"the package is in the wheel: {names}"
        shipped = [name for name in names if name.endswith("_test.py")]
        assert shipped == [], f"no unit test beside a module ships to a layer: {shipped}"
