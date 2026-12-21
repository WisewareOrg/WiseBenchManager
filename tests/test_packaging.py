"""The wheel a layer installs ships the package and none of the unit tests beside its modules."""

import os
import subprocess
import zipfile
from pathlib import Path

import pytest

ROOT = Path(__file__).resolve().parents[1]


class TestTheWheel:
    """ADR 0007: `wisebench`'s wheel, as a layer's `uv sync` builds it from the path source."""

    @pytest.fixture(autouse=True)
    def _wheel(self, tmp_path, layer_project):
        """Build the wheel offline from the worker's uv cache, into `tmp_path/dist`."""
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

    def test_the_wheel_holds_the_package_and_no_test_file(self):
        names = zipfile.ZipFile(self.wheel).namelist()

        assert "wisebench/cli.py" in names, f"the package is in the wheel: {names}"
        shipped = [name for name in names if name.endswith("_test.py") or "conftest" in name]
        assert shipped == [], f"no test file ships to a layer: {shipped}"
