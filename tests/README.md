# Tests

Each fact is proven once, at the lowest tier that can see it. A test class's docstring names the
README section or ADR it verifies.

| Tier | Where | What runs | What it proves | What it may not do |
|---|---|---|---|---|
| unit | `wisebench/<package>/<module>_test.py`, beside its module | one module's functions in the test process; real `git` on temporary repositories and real short-lived child processes where the function's job is to run them, or a fresh interpreter where what is tested is an import; labgrid answered by `labgrid_mock.py` | each fact a function owns, normal-range and robustness cases | start a coordinator, `uv sync`, the `bench` command or a detached job; wait on the clock where timing can be recorded instead |
| contract | `tests/contract/` | one of our adapters against the real off-the-shelf part it wraps: labgrid, mitmproxy, pytest, uv and mise | that the part behaves as our adapter assumes; every call the labgrid mock answers is backed here | test our own logic above the adapter |
| view | `tests/view/` | the Textual app under `run_test`, labgrid answered by the mock | what the operator sees and what each key and command does | reach a real coordinator |
| system | `tests/system/` | the installed `bench` command, detached jobs, a real coordinator, the layer mock (`bench_host.py`), a real terminal | (i) one end-to-end case per entry point; (ii) what only a real process boundary shows: signals, a detached process's stderr and exit, stdin and stdout, a child's environment, a terminal; (iii) two processes meeting on labgrid or a hold record | prove a fact a lower tier already fails for |

Repository-wide gates sit at the top of `tests/`. A gate or a piece of test plumbing is shown to
work once, by a seeded run recorded in the description of the pull request that changes it, never by
a permanent test. A unit test is not part of its module's layer and may import any layer; the
layering gate reads production modules only.

A unit test file is named after its module, `<module>_test.py`, so the two sort side by side; a
contract, view or system test file is `<what it covers>_test.py` in its tier's folder. Only files of
that form are collected (`python_files` in `pyproject.toml`), because the shared coverage check
collects no other.

A system case's docstring says which of (i)–(iii) it is there for.

**Cases.** Cases that take the same path with different data are one equivalence class and keep one
representative (ISO/IEC/IEEE 29119-4 §5.2.1); cases that differ in data and in path are one
parametrized table. The tiers follow DO-178C's levels of requirements-based testing (6.4.3: unit is
low-level testing; contract, view and system are software integration testing) with normal-range and
robustness cases (6.4.2.1, 6.4.2.2). This repository adopts these as method, not conformance.

**Scenarios.** A system scenario (one job run to one ending) runs once; every property of that ending
is asserted in that one case.

**Shared plumbing.** `conftest.py` at the repository root isolates every test's environment, HOME
and state folder. Plumbing more than one tier uses lives at the top of `tests/`; plumbing one tier
uses lives in that tier's folder; a helper with one consumer lives beside that consumer. Test data is
in `tests/fixtures/`, found through `helpers.FIXTURES`.

The measured run is the unit, contract and view tiers. `wise-ci.toml` states `tests/system` under
`[tests] system`, so the shared check leaves it out of the measured run and runs it on its own, where a
failing system test still fails the check. A line no measured test reaches gets a unit test beside its
module, never a system test. Only `os.execvp` ends a process without its coverage being saved, so the
one function that calls it, `bench_run._pass_through`, is also run in a unit test with that one call
mocked.

Every tier runs on every pull request, in parallel (`-n auto`; `-n0` runs serially).
