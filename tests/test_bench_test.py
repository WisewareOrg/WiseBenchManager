"""`BenchTest.run`: one test per failure class, the happy-path order, the real suite."""

import functools
import os
import re
import subprocess
import sys

import pytest
from helpers import (
    FakePlace,
    git,
    head_sha,
    marker_lines,
    repo_with_one_commit,
    write_bench_toml,
    write_lg_env,
    write_suite,
)

from wisebench import bench_test


def test_a_dirty_tree_raises_runtime_error(monkeypatch, tmp_path):
    """A dirty tree raises RuntimeError."""
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    (tmp_path / "tracked.txt").write_text("changed\n")
    bench = bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records")
    with pytest.raises(RuntimeError, match=r"tree is dirty: \["):
        bench.run("env.yaml", [])


def test_a_failing_precondition_hook_is_a_bench_failure(monkeypatch, tmp_path):
    """A failing precondition hook is a bench failure, and bench.log's last line is the error."""
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path, precondition="exit 9")
    bench = bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records")
    with pytest.raises(bench_test.BenchFailure, match="precondition exited 9"):
        bench.run("env.yaml", [])

    lines = next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()
    assert lines[-1].endswith("run error")


def test_a_failing_build_hook_is_a_candidate_failure(monkeypatch, tmp_path):
    """A failing build hook is a candidate failure, marked failed in bench.log."""
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path, build="exit 3")
    bench = bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records")
    with pytest.raises(bench_test.CandidateFailure, match="build exited 3"):
        bench.run("env.yaml", [])

    lines = next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()
    assert any(line.endswith("stage build failed reason=build exited 3") for line in lines)
    assert re.fullmatch(r"bench: \S+ run failed", lines[-1])


def test_a_failing_host_suite_is_a_candidate_failure(monkeypatch, tmp_path):
    """A failing host_suite is a candidate failure."""
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=False)
    bench = bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records")
    with pytest.raises(bench_test.CandidateFailure, match="host_suite failed"):
        bench.run("env.yaml", [])


def test_a_failing_target_suite_is_a_candidate_failure(monkeypatch, tmp_path):
    """A failing target_suite is a candidate failure."""
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=True)
    write_suite(tmp_path, "target_suite", passing=False)
    lg_env = write_lg_env(tmp_path)
    bench = bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records")
    with pytest.raises(bench_test.CandidateFailure, match="target_suite failed"):
        bench.run(lg_env, [])


@pytest.fixture
def lg_env(monkeypatch, tmp_path):
    """A layer checkout in `tmp_path` whose hooks and both suites pass, run with real subprocesses.

    The working directory is the checkout. A test overrides what it needs by writing the
    `bench.toml` or a suite again.

    Args:
        monkeypatch (pytest.MonkeyPatch): Restores the working directory and `subprocess.run`.
        tmp_path (pathlib.Path): The test's own temporary directory.

    Returns:
        str: The path of the labgrid env file (`LG_ENV`).
    """
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=30))
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=True)
    write_suite(tmp_path, "target_suite", passing=True)
    return write_lg_env(tmp_path)


def _stub_subprocess(monkeypatch):
    """Stub `bench_test.subprocess.run`, recording every call's command and environment.

    Args:
        monkeypatch (pytest.MonkeyPatch): pytest's own monkeypatch fixture.

    Returns:
        list[tuple]: One `(command, env)` pair per call, in order -- `command` is the shell
        string for a hook or the arg list for git/pytest; `env` is the `env=` kwarg passed
        (`None` if omitted).
    """
    calls = []

    def fake_run(command, **kwargs):
        recorded = command if isinstance(command, str) else list(command)
        calls.append((recorded, kwargs.get("env")))
        if isinstance(command, list) and command[:2] == ["git", "rev-parse"]:
            return subprocess.CompletedProcess(command, 0, stdout="deadbeef\n")
        if isinstance(command, list) and command[:2] == ["git", "status"]:
            return subprocess.CompletedProcess(command, 0, stdout="")
        return subprocess.CompletedProcess(command, 0)

    monkeypatch.setattr(bench_test.subprocess, "run", fake_run)
    return calls


def test_the_happy_path_calls_everything_in_order(monkeypatch, tmp_path):
    """A normal run calls the hooks, both suites and --bench-candidate, in order."""
    monkeypatch.delenv("PYTHONUNBUFFERED", raising=False)
    monkeypatch.chdir(tmp_path)
    calls = _stub_subprocess(monkeypatch)
    write_bench_toml(tmp_path)
    bench = bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records")

    bench.run("env.yaml", ["-k", "x"])

    rev_parse, status, checkout, precondition, build, bundle, host, target = calls
    assert rev_parse[0][:2] == ["git", "rev-parse"]
    assert status[0][:2] == ["git", "status"]
    assert checkout[0][:2] == ["git", "checkout"]
    assert precondition[0] == "true"
    assert build[0] == "true"
    assert bundle[0] == "true"
    host_command, host_env = host
    target_command, target_env = target
    assert host_command[:4] == [sys.executable, "-m", "pytest", "host_suite"]
    assert "--lg-env" not in host_command
    assert "-k" not in host_command
    assert target_command[:4] == [sys.executable, "-m", "pytest", "target_suite"]
    assert target_command[target_command.index("--lg-env") + 1] == "env.yaml"
    assert target_command[target_command.index("--bench-candidate") + 1] == "deadbeef"
    assert target_command[-2:] == ["-k", "x"]
    for suite_command in (host_command, target_command):
        assert "--capture=tee-sys" in suite_command
    assert target_command.index("--capture=tee-sys") < target_command.index("-k")

    assert "BENCH_SKIP_BUILD" not in precondition[1]
    assert target_env["BENCH_SHA"] == "deadbeef"
    assert host_env["PYTHONUNBUFFERED"] == "1"
    assert target_env["PYTHONUNBUFFERED"] == "1"


def test_each_suite_gets_its_own_record_dir_inside_the_run_folder(monkeypatch, tmp_path):
    """Each suite's BENCH_RECORD_DIR is its stage's folder inside the run folder, and no hook's."""
    monkeypatch.chdir(tmp_path)
    calls = _stub_subprocess(monkeypatch)
    write_bench_toml(tmp_path)

    bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records").run(
        "env.yaml", []
    )

    run_dir = next((tmp_path / "records").rglob("bench.log")).parent.resolve()
    precondition, _build, _bundle, host, target = calls[3:]
    assert precondition[1].get("BENCH_RECORD_DIR") is None
    assert host[1]["BENCH_RECORD_DIR"] == str(run_dir / "host_suite")
    assert target[1]["BENCH_RECORD_DIR"] == str(run_dir / "target_suite")


def test_skip_build_skips_build_bundle_and_the_host_suite(monkeypatch, tmp_path):
    """skip_build skips build, bundle and the host suite, and passes no --bench-candidate."""
    monkeypatch.chdir(tmp_path)
    calls = _stub_subprocess(monkeypatch)
    write_bench_toml(tmp_path)
    bench = bench_test.BenchTest(
        tmp_path, "HEAD", None, result_dir=tmp_path / "records", skip_build=True
    )

    bench.run("env.yaml", ["-k", "x"])

    precondition, target = calls[3:]
    target_command, target_env = target
    assert precondition[0] == "true"
    assert target_command[:4] == [sys.executable, "-m", "pytest", "target_suite"]
    assert "--bench-candidate" not in target_command
    assert target_command[target_command.index("--lg-env") + 1] == "env.yaml"
    assert target_command[-2:] == ["-k", "x"]

    lines = next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()
    assert any(line.endswith("stage build skipped") for line in lines)
    assert any(line.endswith("stage bundle skipped") for line in lines)
    assert any(line.endswith("stage host_suite skipped") for line in lines)
    assert not any(line.endswith("stage build started") for line in lines)

    assert precondition[1]["BENCH_SKIP_BUILD"] == "true"
    assert target_env["BENCH_SKIP_BUILD"] == "true"


def test_a_real_pytest_subprocess_clears_addopts(tmp_path, monkeypatch):
    """_run_suite clears the checkout's ini-file addopts."""
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=30))
    ini = '[tool.pytest.ini_options]\naddopts = "--no-such-option"\n'
    (tmp_path / "pyproject.toml").write_text(ini)
    write_suite(tmp_path, "suite", passing=True)
    bench = bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records")
    with open(tmp_path / "bench.log", "ab+") as log:
        bench._run_suite("suite_stage", tmp_path / "run", "suite", {**os.environ}, [], log)


def test_run_suite_raises_bench_failure_when_pytest_itself_faults(tmp_path, monkeypatch):
    """pytest exiting nonzero for a usage error is BenchFailure, not CandidateFailure."""
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=30))
    write_suite(tmp_path, "suite", passing=True)
    bench = bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records")
    with (
        open(tmp_path / "bench.log", "w") as log,
        pytest.raises(bench_test.BenchFailure, match="pytest exited"),
    ):
        bench._run_suite(
            "suite_stage", tmp_path / "run", "suite", {**os.environ}, ["--no-such-flag"], log
        )


def test_a_fixture_setup_error_is_a_bench_failure_not_a_candidate_failure(tmp_path, monkeypatch):
    """A fixture raising during setup is a bench failure, not a candidate failure."""
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=30))
    suite = tmp_path / "suite"
    suite.mkdir()
    (suite / "test_one.py").write_text(
        "import pytest\n\n"
        "@pytest.fixture\n"
        "def broken():\n"
        "    raise RuntimeError('board unreachable')\n\n"
        "def test_one(broken):\n"
        "    pass\n"
    )
    bench = bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records")
    with (
        open(tmp_path / "bench.log", "w") as log,
        pytest.raises(bench_test.BenchFailure, match="pytest exited"),
    ):
        bench._run_suite("suite_stage", tmp_path / "run", "suite", {**os.environ}, [], log)


def test_hook_output_and_every_marker_land_in_bench_log_in_order(lg_env, tmp_path, capsys):
    """Hook output and every marker land in bench.log, in order; nothing prints to a terminal."""
    write_bench_toml(tmp_path, precondition="echo precondition-output")
    bench = bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records")

    bench.run(lg_env, [])

    assert capsys.readouterr() == ("", "")
    log_text = next((tmp_path / "records").rglob("bench.log")).read_text()
    assert "precondition-output" in log_text
    first_bench_line = next(line for line in log_text.splitlines() if line.startswith("bench: "))
    assert re.match(r"^bench: \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\+00:00 ", first_bench_line)
    lines = [
        re.sub(r"^bench: \S+ ", "", line)
        for line in log_text.splitlines()
        if line.startswith("bench: ")
    ]
    checkout_end = next(line for line in lines if line.startswith("stage checkout p"))
    assert re.fullmatch(r"stage checkout passed sha=[0-9a-f]{40}", checkout_end)
    assert lines == [
        "run started kind=test ref=HEAD",
        "stage checkout started",
        checkout_end,
        "stage precondition started",
        "stage precondition passed",
        "stage build started",
        "stage build passed",
        "stage bundle started",
        "stage bundle passed",
        "stage host_suite started",
        "test queued host_suite/test_one.py::test_one",
        "test started host_suite/test_one.py::test_one",
        "stage host_suite passed",
        "stage target_suite started",
        "test queued target_suite/test_one.py::test_one",
        "test started target_suite/test_one.py::test_one",
        "stage target_suite passed",
        "run passed",
    ]


def test_run_started_line_carries_the_pr_number_when_one_is_given(lg_env, tmp_path):
    """BenchTest(pr=7, kind=run) writes `run started kind=run ref=<ref> pr=7`."""
    write_bench_toml(tmp_path, precondition="true")
    bench = bench_test.BenchTest(
        tmp_path, "HEAD", None, result_dir=tmp_path / "records", kind="run", pr=7
    )

    bench.run(lg_env, [])

    log_text = next((tmp_path / "records").rglob("bench.log")).read_text()
    lines = [
        re.sub(r"^bench: \S+ ", "", line)
        for line in log_text.splitlines()
        if line.startswith("bench: ")
    ]
    assert lines[0] == "run started kind=run ref=HEAD pr=7"


def test_a_pinned_sha_is_built_though_the_ref_now_names_another_commit(lg_env, tmp_path):
    """BenchTest(sha=...) builds `sha`; the record still says `ref=<as typed>`."""
    pinned = head_sha(tmp_path)
    (tmp_path / "tracked.txt").write_text("two\n")
    git(tmp_path, "commit", "-q", "-am", "second")
    write_bench_toml(tmp_path, precondition="printf %s $BENCH_SHA > bench_sha.txt")
    bench = bench_test.BenchTest(
        tmp_path, "HEAD", None, result_dir=tmp_path / "records", sha=pinned
    )

    bench.run(lg_env, [])

    assert (tmp_path / "bench_sha.txt").read_text() == pinned
    assert (tmp_path / "tracked.txt").read_text() == "one\n"
    lines = marker_lines(tmp_path)
    assert lines[0] == "run started kind=test ref=HEAD"
    assert f"stage checkout passed sha={pinned}" in lines
    assert lines[-1] == "run passed"


def _recording_post(tmp_path):
    """Return `(post, calls)`; each call records its argument and the marker lines so far."""
    calls = []

    def post(outcome, run_dir):
        calls.append((outcome, marker_lines(tmp_path), run_dir))

    return post, calls


def test_a_passing_run_posts_none_in_a_posted_stage_before_run_passed(lg_env, tmp_path):
    """A passing run calls post(None) inside `stage posted`, before `run passed`."""
    post, calls = _recording_post(tmp_path)

    bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records").run(
        lg_env, [], post=post
    )

    assert len(calls) == 1
    assert calls[0][0] is None
    assert calls[0][1][-1] == "stage posted started"
    assert calls[0][2].parent == tmp_path / "records", "post is given the run's own folder"
    assert (calls[0][2] / "bench.log").is_file(), "the folder is the one holding the log"
    assert marker_lines(tmp_path)[-4:] == [
        "stage target_suite passed",
        "stage posted started",
        "stage posted passed",
        "run passed",
    ]


def test_a_target_suite_failure_posts_the_failure_then_reraises_after_run_failed(lg_env, tmp_path):
    """A target-suite failure is posted inside `stage posted`, then `run failed`, then raised."""
    write_suite(tmp_path, "target_suite", passing=False)
    post, calls = _recording_post(tmp_path)

    with pytest.raises(bench_test.CandidateFailure, match="target_suite failed") as raised:
        bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records").run(
            lg_env, [], post=post
        )

    assert len(calls) == 1
    assert calls[0][0] is raised.value
    assert calls[0][1][-1] == "stage posted started"
    lines = marker_lines(tmp_path)
    assert lines[-3] == "stage posted started"
    assert lines[-2] == "stage posted passed"
    assert lines[-1] == "run failed"


def test_stage_names_are_fixed_regardless_of_the_configured_suite_paths(lg_env, tmp_path):
    """Stage names in bench.log are the fixed host_suite/target_suite, not the configured paths."""
    write_bench_toml(tmp_path, host_suite="suites/host", target_suite="suites/target")
    write_suite(tmp_path, "suites/host", passing=True)
    write_suite(tmp_path, "suites/target", passing=True)
    bench = bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records")

    bench.run(lg_env, [])

    log_text = next((tmp_path / "records").rglob("bench.log")).read_text()
    marker_lines = [
        line for line in log_text.splitlines() if line.startswith("bench: ") and " stage " in line
    ]
    assert any(line.endswith("stage host_suite started") for line in marker_lines)
    assert any(line.endswith("stage target_suite started") for line in marker_lines)
    assert not any("suites/host" in line or "suites/target" in line for line in marker_lines)


def test_a_keyboardinterrupt_during_a_hook_is_an_error_and_reraises(monkeypatch, tmp_path):
    """A KeyboardInterrupt during a hook is an error, reraised."""
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    real_run = subprocess.run

    def fake_run(command, **kwargs):
        if command == "true":
            raise KeyboardInterrupt
        return real_run(command, **kwargs, timeout=30)

    monkeypatch.setattr(bench_test.subprocess, "run", fake_run)
    bench = bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records")

    with pytest.raises(KeyboardInterrupt):
        bench.run("env.yaml", [])

    lines = next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()
    assert any(line.endswith("stage precondition error reason=KeyboardInterrupt") for line in lines)
    assert lines[-1].endswith("run error")


def test_suite_records_land_in_the_run_folder_and_nowhere_else(monkeypatch, tmp_path):
    """Both suites' report.jsonl and run.json land in the run folder, with no sibling folders."""
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=60))
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=True)
    write_suite(tmp_path, "target_suite", passing=True)
    lg_env = write_lg_env(tmp_path)

    bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records").run(lg_env, [])

    run_dir = next((tmp_path / "records").rglob("bench.log")).parent
    for stage in ("host_suite", "target_suite"):
        assert (run_dir / stage / "report.jsonl").is_file()
        assert (run_dir / stage / "run.json").is_file()
    assert [p.name for p in (tmp_path / "records").iterdir()] == [run_dir.name]
    assert sorted(p.name for p in run_dir.iterdir()) == ["bench.log", "host_suite", "target_suite"]


_MARKER = r"bench: \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\+00:00 "


def test_a_suite_writes_queued_setup_and_started_markers_around_its_live_output(
    monkeypatch, tmp_path
):
    """A suite's tests are queued, its bench_candidate fixture set up once, and output follows."""
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=60))
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path)
    write_suite(tmp_path, "host_suite", passing=True)
    target = tmp_path / "target_suite"
    target.mkdir()
    (target / "conftest.py").write_text(
        "import pytest\n"
        "@pytest.fixture(scope='session')\n"
        "def installs_candidate(bench_candidate):\n"
        "    return bench_candidate\n"
        "@pytest.fixture(scope='session')\n"
        "def plain_fixture():\n"
        "    return 1\n"
    )
    (target / "test_marked.py").write_text(
        "def test_prints(installs_candidate, plain_fixture):\n"
        "    print('distinctive-output-line')\n"
        "def test_second():\n"
        "    pass\n"
    )
    lg_env = write_lg_env(tmp_path)

    bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records").run(lg_env, [])

    lines = next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()
    begin = next(i for i, line in enumerate(lines) if line.endswith("stage target_suite started"))
    end = next(i for i, line in enumerate(lines) if line.endswith("stage target_suite passed"))
    section = lines[begin:end]
    marks = [re.sub(rf"^{_MARKER}", "", line) for line in section if re.match(rf"^{_MARKER}", line)]
    queued = [m for m in marks if m.startswith("test queued ")]
    assert [q.rsplit("::", 1)[1] for q in queued] == ["test_prints", "test_second"]
    assert all(
        q.split(" ", 2)[2].endswith("test_marked.py::" + q.rsplit("::", 1)[1]) for q in queued
    )
    setups = [m for m in marks if m.startswith("setup ")]
    assert setups == ["setup installs_candidate started"]
    started = [m for m in marks if m.startswith("test started ")]
    prints_id = queued[0].split(" ", 2)[2]
    assert started[0] == f"test started {prints_id}"
    started_at = next(
        i for i, line in enumerate(section) if line.endswith(f"test started {prints_id}")
    )
    assert section.index("distinctive-output-line") > started_at
    first_queued = next(i for i, line in enumerate(section) if " test queued " in line)
    setup_at = next(i for i, line in enumerate(section) if " setup " in line)
    assert first_queued < setup_at < started_at


def test_a_post_that_raises_ends_the_log_with_posted_error_then_run_error_and_propagates(
    lg_env, tmp_path
):
    """A raising `post` logs `stage posted error`, then `run error` last, and propagates."""

    def post(outcome, run_dir):
        raise OSError("github unreachable")

    with pytest.raises(OSError, match="github unreachable"):
        bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records").run(
            lg_env, [], post=post
        )

    lines = marker_lines(tmp_path)
    assert lines[-3] == "stage posted started"
    assert lines[-2].startswith("stage posted error")
    assert lines[-1] == "run error"


def test_a_bench_failure_is_never_posted_and_ends_the_log_with_run_error(monkeypatch, tmp_path):
    """A failing precondition never calls post, writes no `stage posted`, and ends `run error`."""
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=30))
    monkeypatch.chdir(tmp_path)
    repo_with_one_commit(tmp_path)
    write_bench_toml(tmp_path, precondition="exit 9")
    post, calls = _recording_post(tmp_path)

    with pytest.raises(bench_test.BenchFailure, match="precondition exited 9"):
        bench_test.BenchTest(tmp_path, "HEAD", None, result_dir=tmp_path / "records").run(
            "env.yaml", [], post=post
        )

    assert calls == []
    lines = marker_lines(tmp_path)
    assert not any(line.startswith("stage posted") for line in lines)
    assert lines[-1] == "run error"


def _held_run(monkeypatch, tmp_path, place, machine="raspberrypi3"):
    """A stubbed run holding `place`; returns the run, its recorded calls and the place's calls
    as they stood at each suite's start, by suite path."""
    calls = _stub_subprocess(monkeypatch)
    write_bench_toml(tmp_path)
    bench = bench_test.BenchTest(
        tmp_path, "HEAD", None, result_dir=tmp_path / "records", place=place, machine=machine
    )
    return bench, calls


def test_the_place_is_held_at_the_run_priority_around_the_target_suite_only(monkeypatch, tmp_path):
    place = FakePlace()
    at_start = {}
    bench, _ = _held_run(monkeypatch, tmp_path, place)
    stub = bench_test.subprocess.run

    def watching(command, **kwargs):
        if isinstance(command, list) and command[3:4] in (["host_suite"], ["target_suite"]):
            at_start[command[3]] = list(place.calls)
        return stub(command, **kwargs)

    monkeypatch.setattr(bench_test.subprocess, "run", watching)
    bench.run("env.yaml", [])

    assert at_start == {"host_suite": [], "target_suite": ["hold:-1"]}
    assert place.calls == ["hold:-1", "released"]


def test_the_place_is_released_when_the_target_suite_fails(lg_env, tmp_path):
    write_suite(tmp_path, "target_suite", passing=False)
    place = FakePlace()

    with pytest.raises(bench_test.CandidateFailure):
        bench_test.BenchTest(
            tmp_path, "HEAD", None, result_dir=tmp_path / "records", place=place
        ).run(lg_env, [])

    assert place.calls == ["hold:-1", "released"]


def test_a_failing_precondition_holds_nothing(lg_env, tmp_path):
    write_bench_toml(tmp_path, precondition="exit 9")
    place = FakePlace()

    with pytest.raises(bench_test.BenchFailure):
        bench_test.BenchTest(
            tmp_path, "HEAD", None, result_dir=tmp_path / "records", place=place
        ).run(lg_env, [])

    assert place.calls == []


def test_every_hook_and_suite_gets_the_machine_and_the_run_priority(monkeypatch, tmp_path):
    bench, calls = _held_run(monkeypatch, tmp_path, FakePlace(), machine="raspberrypi3")
    bench.run("env.yaml", [])

    envs = [env for _, env in calls[3:]]
    assert len(envs) == 5
    assert {env["BENCH_MACHINE"] for env in envs} == {"raspberrypi3"}
    assert {env["BENCH_PRIORITY"] for env in envs} == {"-1"}


def test_a_run_without_a_machine_sets_no_bench_machine(monkeypatch, tmp_path):
    monkeypatch.delenv("BENCH_MACHINE", raising=False)
    bench, calls = _held_run(monkeypatch, tmp_path, None, machine=None)
    bench.run("env.yaml", [])

    assert all("BENCH_MACHINE" not in env for _, env in calls[3:])
