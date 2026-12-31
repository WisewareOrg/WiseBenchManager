"""What is in an image: its size, packages, what needs what, licences and layer revisions, from buildhistory."""

import re
import subprocess
from pathlib import Path

EDGE = re.compile(r'^"([^"]+)" -> "([^"]+)"')


BUILD = re.compile(r"Build (\d+)")


def current_for(history: Path, relative: str, buildname: str) -> bool:
    """Whether what buildhistory holds at `relative` is what the call named `buildname` left.

    Buildhistory is shared and each call overwrites it. It is still this call's if the last commit that touched the
    path was made by this call or an earlier one, and no later call has changed it.

    Args:
        history: The buildhistory git repository.
        relative: The path inside it to ask about.
        buildname: The BUILDNAME of the call.

    Returns:
        True when the last commit touching the path names this call or an earlier one.
    """
    try:
        subject = subprocess.run(
            ["git", "-C", str(history), "log", "-1", "--format=%s", "--", relative],
            capture_output=True,
            text=True,
            timeout=30,
            check=True,
        ).stdout
    except (OSError, subprocess.SubprocessError):
        return False
    found = BUILD.search(subject)
    return bool(found) and found.group(1) <= buildname


def layers(history: Path) -> dict[str, str]:
    """The layer revisions buildhistory recorded.

    Args:
        history: The buildhistory directory.

    Returns:
        Layer name to `branch:revision`; empty when `metadata-revs` cannot be read.
    """
    out: dict[str, str] = {}
    try:
        for line in (history / "metadata-revs").read_text(encoding="utf-8", errors="replace").splitlines():
            name, sep, rev = line.partition("=")
            if sep:
                out[name.strip()] = rev.strip()
    except OSError:
        pass
    return out


def _image_dir(history: Path, machine: str, target: str) -> Path | None:
    """The buildhistory directory of one image target under whichever libc holds it.

    Args:
        history: The buildhistory directory.
        machine: The machine name.
        target: The image recipe.

    Returns:
        The directory, or None when there is none.
    """
    base = history / "images" / machine.replace("-", "_")
    for libc in sorted(base.glob("*")) if base.is_dir() else []:
        candidate = libc / target
        if candidate.is_dir():
            return candidate
    return None


def _licences(history: Path, recipes: set[str]) -> dict[str, str]:
    """The licence of each recipe, from the first architecture directory that holds it.

    Args:
        history: The buildhistory directory.
        recipes: The recipes to look up.

    Returns:
        Recipe to licence, for the recipes found.
    """
    out: dict[str, str] = {}
    for arch in sorted((history / "packages").glob("*")):
        for recipe in recipes - out.keys():
            latest = arch / recipe / "latest"
            if latest.is_file():
                for line in latest.read_text(encoding="utf-8", errors="replace").splitlines():
                    if line.startswith("LICENSE ="):
                        out[recipe] = line.partition("=")[2].strip().strip('"')
                        break
    return out


def image(history: Path, machine: str, target: str) -> dict | None:
    """What buildhistory holds about an image.

    Args:
        history: The buildhistory directory.
        machine: The machine name.
        target: The image recipe.

    Returns:
        `{rootfs_kib, packages: [[name, recipe, version, size_kib]], needs: [[a, b]], licences}`, or None when there
        is no such image.
    """
    directory = _image_dir(history, machine, target)
    if directory is None:
        return None
    rootfs = None
    try:
        for line in (directory / "image-info.txt").read_text(encoding="utf-8", errors="replace").splitlines():
            if line.startswith("IMAGESIZE ="):
                rootfs = int(line.partition("=")[2].strip())
    except (OSError, ValueError):
        pass
    packages: list[list] = []
    try:
        info = directory / "installed-package-info.txt"
        for line in info.read_text(encoding="utf-8", errors="replace").splitlines():
            parts = line.split()
            if len(parts) >= 5:
                packages.append([parts[0], parts[2], parts[3], int(parts[4])])
    except (OSError, ValueError):
        pass
    index = {p[0]: i for i, p in enumerate(packages)}
    needs: list[list[int]] = []
    try:
        for line in (directory / "depends.dot").read_text(encoding="utf-8", errors="replace").splitlines():
            found = EDGE.match(line)
            if found and found.group(1) in index and found.group(2) in index:
                needs.append([index[found.group(1)], index[found.group(2)]])
    except OSError:
        pass
    return {
        "rootfs_kib": rootfs,
        "packages": packages,
        "needs": needs,
        "licences": _licences(history, {p[1] for p in packages}),
    }
