"""A process that waits in a place's line through `labgrid_adapter`, as a job does.

Usage: adapter_waiter.py PLACE PRIORITY LOG RELEASE_FILE

Appends `got` to LOG once it holds the place, keeps it while RELEASE_FILE does not exist, and then
releases it; appends `cancelled` and exits 0 when its wait is cancelled from outside.
"""

import sys
import time
from pathlib import Path

from wisebench.labgrid_adapter import Cancelled, Place

place, priority, log, release = sys.argv[1], int(sys.argv[2]), Path(sys.argv[3]), Path(sys.argv[4])
try:
    with Place(place).hold(priority):
        with open(log, "a") as out:
            out.write("got\n")
        while not release.exists():
            time.sleep(0.05)
except Cancelled:
    with open(log, "a") as out:
        out.write("cancelled\n")
