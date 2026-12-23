"""The typed pytest stash keys the plugin and the `proxy` fixture share."""

from datetime import datetime
from pathlib import Path

import pytest

RUN_START = pytest.StashKey[datetime]()
RUN_DIR = pytest.StashKey[Path | None]()
PROXY_COUNT = pytest.StashKey[int]()
