"""Log one step of the layer mock, and do what the control file says.

`LayerMock` copies this file into the layer mock's `tools/`, beside `layer_mock.json`, which names
the log and control files. A hook runs it with the step's name; a suite calls `record`.
"""

import json
import os
import signal
import subprocess
import sys
import time
from pathlib import Path

_PATHS = json.loads(Path(__file__).with_name("layer_mock.json").read_text())
LOG = Path(_PATHS["log"])
CONTROL = Path(_PATHS["control"])


def record(step, args=(), module="", image=None):
    head = subprocess.run(
        ["git", "rev-parse", "HEAD"], capture_output=True, text=True
    ).stdout.strip()
    seen = ("LAYER_MOCK_MISE",)
    env = {
        key: value for key, value in os.environ.items() if key.startswith("BENCH_") or key in seen
    }
    with LOG.open("a") as log:
        line = {
            "step": step,
            "cwd": os.getcwd(),
            "head": head,
            "env": env,
            "args": list(args),
            "time": time.time(),
            "module": module,
            "image": None if image is None else str(image),
        }
        log.write(json.dumps(line) + "\n")
    outcome = json.loads(CONTROL.read_text()).get(step, "pass") if CONTROL.exists() else "pass"
    if outcome == "overrun":
        os.kill(os.getppid(), signal.SIGALRM)
        time.sleep(60)
    if outcome == "hang":
        time.sleep(60)
    return outcome


if __name__ == "__main__":
    sys.exit(0 if record(sys.argv[1]) == "pass" else 1)
