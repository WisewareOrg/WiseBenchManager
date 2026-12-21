"""The wheel a layer installs ships the package and none of the unit tests beside its modules."""

import os
import subprocess
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


class TestTheWheel:
    """`wisebench`'s wheel, as a layer's `uv sync` builds it from the path source."""

    def test_the_wheel_holds_the_package_and_no_test_file(self, tmp_path, layer_project):
        build = subprocess.run(
            ["mise", "exec", "--", "uv", "build", "--wheel", "--out-dir", "dist", str(ROOT)],
            cwd=tmp_path,
            env={**os.environ, "UV_CACHE_DIR": str(layer_project.cache), "UV_OFFLINE": "1"},
            capture_output=True,
            text=True,
        )
        assert build.returncode == 0, f"the wheel builds: {build.stderr}"
        (wheel,) = (tmp_path / "dist").glob("*.whl")

        names = zipfile.ZipFile(wheel).namelist()

        assert "wisebench/cli.py" in names, f"the package is in the wheel: {names}"
        shipped = [name for name in names if name.endswith("_test.py") or "conftest" in name]
        assert shipped == [], f"no test file ships to a layer: {shipped}"
