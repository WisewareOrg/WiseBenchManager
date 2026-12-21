# Tests

Each fact is proven once, at the lowest tier that can see it. A test class's docstring names the
README section or ADR it verifies.

| Tier | Where | What runs | What it proves | What it may not do |
|---|---|---|---|---|
| unit | `wisebench/<package>/<module>_test.py`, beside its module | one module's functions in the test process; real `git` on temporary repositories and real short-lived child processes where the function's job is to run them; labgrid answered by `labgrid_stand_in.py` | each fact a function owns, normal-range and robustness cases | start a coordinator, `uv sync`, the `bench` command or a detached job; wait on the clock where timing can be recorded instead |
| contract | `tests/contract/` | one of our adapters against the real off-the-shelf part it wraps: labgrid, mitmproxy, pytest, uv and mise | that the part behaves as our adapter assumes; every call the labgrid stand-in answers is backed here | test our own logic above the adapter |
| view | `tests/view/` | the Textual app under `run_test`, labgrid answered by the stand-in | what the operator sees and what each key and command does | reach a real coordinator |
| system | `tests/system/` | the installed `bench` command, detached jobs, a real coordinator, the layer mock (`bench_host.py`), a real terminal | (i) one end-to-end case per entry point; (ii) what only a real process boundary shows: signals, a detached process's stderr and exit, stdin and stdout, a child's environment, a terminal; (iii) two processes meeting on labgrid or a hold record | prove a fact a lower tier already fails for |

Repository-wide gates (`test_layering.py`, `test_packaging.py`) sit at the top of `tests/`.

A unit test file is named after its module, `<module>_test.py`, so the two sort side by side; a
contract, view or system test file is `test_<what it covers>.py` in its tier's folder.

A system case's docstring says which of (i)–(iii) it is there for.

**Cases.** Cases that take the same path with different data are one equivalence class and keep one
representative (ISO/IEC/IEEE 29119-4 §5.2.1); cases that differ in data and in path are one
parametrized table. The tiers follow DO-178C's levels of requirements-based testing (6.4.3: unit is
low-level testing; contract, view and system are software integration testing) with normal-range and
robustness cases (6.4.2.1, 6.4.2.2). This repository adopts these as method, not conformance.

**Scenarios.** A system scenario (one job run to one ending) runs once; every property of that ending
is asserted in that one case.

**Shared plumbing.** `conftest.py` at the repository root isolates every test's HOME and state folder.
`tests/helpers.py`, `bench_host.py`, `status_helpers.py` and `labgrid_stand_in.py` import from every
tier; `tests/contract/pytester_suite.py` is the contract tier's own, for the suites the plugin and
proxy tests run. A helper with one consumer lives beside that consumer. Test data is in `tests/fixtures/`, found
through `helpers.FIXTURES`.

Every tier runs on every pull request, in parallel (`-n auto`; `-n0` runs serially).
