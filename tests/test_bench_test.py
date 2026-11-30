"""`BenchTest`: one run in one folder, in two parts.

`begin` opens the run's folder and log; `build_stages` runs the precondition, build, bundle and
host suite in the builder's tree; `board_stages` runs the precondition and target suite in the
board's checkout. The last method called ends the run.
"""

import functools
import os
import re
import subprocess
import sys
from types import SimpleNamespace

import pytest
from helpers import (
    git,
    head_sha,
    marker_lines,
    repo_with_one_commit,
    write_bench_toml,
    write_lg_env,
    write_suite,
)

from wisebench import bench_test, errors


@pytest.fixture(autouse=True)
def _bounded_subprocesses(monkeypatch):
    """Every subprocess of a run ends within a minute."""
    monkeypatch.setattr(bench_test.subprocess, "run", functools.partial(subprocess.run, timeout=60))


def make_layer(tmp_path, *, passing=(True, True), second_commit=False, extra=None, **toml):
    """A layer repo `origin`, and the builder's clone and the board's clone of it.

    Args:
        tmp_path (pathlib.Path): Where the three live.
        passing (tuple[bool, bool]): Whether the host suite and the target suite pass.
        second_commit (bool): Add a commit after the one `sha` names, so HEAD is another commit.
        extra (callable | None): Called with `origin` to add files before the commit.
        **toml: Hooks and suites for `write_bench_toml`.

    Returns:
        types.SimpleNamespace: `origin`, `builder`, `tree` (the board's checkout) and `sha`.
    """
    origin = tmp_path / "origin"
    origin.mkdir()
    repo_with_one_commit(origin)
    write_bench_toml(origin, **toml)
    write_suite(origin, toml.get("host_suite", "host_suite"), passing=passing[0])
    write_suite(origin, toml.get("target_suite", "target_suite"), passing=passing[1])
    if extra:
        extra(origin)
    git(origin, "add", "-A")
    git(origin, "commit", "-q", "-m", "layer")
    sha = head_sha(origin)
    if second_commit:
        (origin / "tracked.txt").write_text("two\n")
        git(origin, "commit", "-q", "-am", "second")
    for name in ("builder", "tree"):
        subprocess.run(["git", "clone", "-q", str(origin), str(tmp_path / name)], check=True)
    return SimpleNamespace(
        origin=origin,
        builder=tmp_path / "builder",
        tree=tmp_path / "tree",
        sha=sha,
        partial=tmp_path / "images" / sha / "m.partial",
        final=tmp_path / "images" / sha / "m",
    )


def make_bench(tmp_path, layer, **options):
    """The `BenchTest` of the layer's sha, recording into `tmp_path/records`."""
    options.setdefault("priority", -1)
    options.setdefault("machine", "m")
    options.setdefault("kind", "test")
    options.setdefault("name", f"hand-zero-1-{layer.sha[:7]}")
    return bench_test.BenchTest(
        layer.tree,
        "HEAD",
        None,
        result_dir=tmp_path / "records",
        builder=layer.builder,
        sha=layer.sha,
        **options,
    )


def run_all(tmp_path, layer, *, args=(), post=None, bench=None, **options):
    """Run a run's two parts: begin, the builder's stages unless skipped, the board's stages."""
    bench = bench or make_bench(tmp_path, layer, **options)
    lg_env = write_lg_env(layer.tree)
    bench.begin()
    if options.get("skip_build"):
        bench.skip_build_stages("--skip-build")
    else:
        bench.build_stages(layer.partial, post=post)
    bench.board_stages(lg_env, layer.final, list(args), post=post)
    return bench


def log_lines(tmp_path):
    """The run's `bench.log`, line by line."""
    return next((tmp_path / "records").rglob("bench.log")).read_text().splitlines()


def test_a_dirty_tree_raises_runtime_error(tmp_path):
    layer = make_layer(tmp_path, precondition="touch ran")
    (layer.builder / "tracked.txt").write_text("changed\n")
    bench = make_bench(tmp_path, layer)
    bench.begin()

    with pytest.raises(RuntimeError, match=r"tree is dirty: \["):
        bench.build_stages(layer.partial)

    assert not (layer.builder / "ran").exists()


def test_a_dirty_board_checkout_raises_runtime_error_before_its_precondition(tmp_path):
    layer = make_layer(tmp_path, precondition="touch ran")
    bench = make_bench(tmp_path, layer)
    bench.begin()
    bench.build_stages(layer.partial)
    (layer.tree / "tracked.txt").write_text("changed\n")

    with pytest.raises(RuntimeError, match=r"tree is dirty: \["):
        bench.board_stages(write_lg_env(layer.tree), layer.final, [])

    assert not (layer.tree / "ran").exists()


def test_a_failing_precondition_hook_is_a_bench_failure(tmp_path):
    layer = make_layer(tmp_path, precondition="exit 9")
    bench = make_bench(tmp_path, layer)
    bench.begin()

    with pytest.raises(errors.BenchFailure, match="precondition exited 9"):
        bench.build_stages(layer.partial)

    assert log_lines(tmp_path)[-1].endswith("run error")


def test_a_failing_precondition_hook_in_the_boards_checkout_is_a_bench_failure(tmp_path):
    layer = make_layer(
        tmp_path,
        precondition="sh pre.sh",
        extra=lambda origin: (origin / "pre.sh").write_text(
            '[ "$(basename "$PWD")" = builder ] || exit 9\n'
        ),
    )
    bench = make_bench(tmp_path, layer)
    bench.begin()
    bench.build_stages(layer.partial)

    with pytest.raises(errors.BenchFailure, match="precondition exited 9"):
        bench.board_stages(write_lg_env(layer.tree), layer.final, [])

    assert log_lines(tmp_path)[-1].endswith("run error")


def test_a_failing_build_hook_is_a_candidate_failure(tmp_path):
    layer = make_layer(tmp_path, build="exit 3")
    bench = make_bench(tmp_path, layer)
    bench.begin()

    with pytest.raises(errors.CandidateFailure, match="build exited 3"):
        bench.build_stages(layer.partial)

    lines = log_lines(tmp_path)
    assert any(line.endswith("stage build failed reason=build exited 3") for line in lines)
    assert re.fullmatch(r"bench: \S+ run failed", lines[-1])


def test_a_failing_host_suite_is_a_candidate_failure(tmp_path):
    layer = make_layer(tmp_path, passing=(False, True))
    bench = make_bench(tmp_path, layer)
    bench.begin()

    with pytest.raises(errors.CandidateFailure, match="host_suite failed"):
        bench.build_stages(layer.partial)

    assert log_lines(tmp_path)[-1].endswith("run failed")


def test_a_failing_target_suite_is_a_candidate_failure(tmp_path):
    layer = make_layer(tmp_path, passing=(True, False))

    with pytest.raises(errors.CandidateFailure, match="target_suite failed"):
        run_all(tmp_path, layer)


def recording(monkeypatch):
    """Record every hook and suite command with its environment and tree; pytest is not run.

    Returns:
        list[tuple]: `(command, env, cwd)` per hook (a string) and per suite (an argument list
        starting with the interpreter), in order; git runs for real.
    """
    calls = []
    real = bench_test.subprocess.run

    def run(command, **kwargs):
        if isinstance(command, str) or command[0] == sys.executable:
            calls.append((command, kwargs.get("env"), os.path.realpath(kwargs.get("cwd", "."))))
        if not isinstance(command, str) and command[0] == sys.executable:
            return subprocess.CompletedProcess(command, 0)
        return real(command, **kwargs)

    monkeypatch.setattr(bench_test.subprocess, "run", run)
    return calls


def test_the_happy_path_calls_everything_in_order(monkeypatch, tmp_path):
    monkeypatch.delenv("PYTHONUNBUFFERED", raising=False)
    layer = make_layer(tmp_path)
    calls = recording(monkeypatch)

    run_all(tmp_path, layer, args=["-k", "x"])

    pre_b, build, bundle, host, pre_t, target = calls
    assert [c[0] for c in (pre_b, build, bundle, pre_t)] == ["true"] * 4
    builder, tree = os.path.realpath(layer.builder), os.path.realpath(layer.tree)
    assert [c[2] for c in (pre_b, build, bundle, host)] == [builder] * 4
    assert [c[2] for c in (pre_t, target)] == [tree] * 2
    host_command, host_env = host[0], host[1]
    target_command, target_env = target[0], target[1]
    assert host_command[:4] == [sys.executable, "-m", "pytest", "host_suite"]
    assert "--lg-env" not in host_command
    assert "-k" not in host_command
    assert target_command[:4] == [sys.executable, "-m", "pytest", "target_suite"]
    assert target_command[target_command.index("--lg-env") + 1].endswith("env.yaml")
    assert target_command[target_command.index("--bench-candidate") + 1] == layer.sha
    assert target_command[-2:] == ["-k", "x"]
    for suite_command in (host_command, target_command):
        assert "--capture=tee-sys" in suite_command
    assert target_command.index("--capture=tee-sys") < target_command.index("-k")
    assert "BENCH_SKIP_BUILD" not in pre_b[1]
    assert target_env["BENCH_SHA"] == layer.sha
    assert host_env["PYTHONUNBUFFERED"] == target_env["PYTHONUNBUFFERED"] == "1"


def test_the_builders_stages_get_the_partial_image_folder_and_the_boards_the_final_one(
    monkeypatch, tmp_path
):
    layer = make_layer(tmp_path)
    calls = recording(monkeypatch)

    run_all(tmp_path, layer)

    pre_b, build, bundle, host, pre_t, target = calls
    for call in (pre_b, build, bundle, host):
        assert call[1]["BENCH_IMAGE_DIR"] == str(layer.partial)
    assert target[1]["BENCH_IMAGE_DIR"] == str(layer.final)
    assert pre_t[1]["BENCH_IMAGE_DIR"] == str(layer.final)


def test_each_suite_gets_its_own_record_dir_inside_the_run_folder(monkeypatch, tmp_path):
    layer = make_layer(tmp_path)
    calls = recording(monkeypatch)

    run_all(tmp_path, layer)

    run_dir = next((tmp_path / "records").rglob("bench.log")).parent.resolve()
    pre_b, _build, _bundle, host, pre_t, target = calls
    assert pre_b[1].get("BENCH_RECORD_DIR") is None
    assert pre_t[1].get("BENCH_RECORD_DIR") is None
    assert host[1]["BENCH_RECORD_DIR"] == str(run_dir / "host_suite")
    assert target[1]["BENCH_RECORD_DIR"] == str(run_dir / "target_suite")


def test_skip_build_skips_build_bundle_and_the_host_suite(monkeypatch, tmp_path):
    layer = make_layer(tmp_path)
    calls = recording(monkeypatch)

    run_all(tmp_path, layer, args=["-k", "x"], skip_build=True)

    precondition, target = calls
    target_command, target_env = target[0], target[1]
    assert precondition[0] == "true"
    assert precondition[2] == os.path.realpath(layer.tree)
    assert target_command[:4] == [sys.executable, "-m", "pytest", "target_suite"]
    assert "--bench-candidate" not in target_command
    assert target_command[-2:] == ["-k", "x"]
    lines = log_lines(tmp_path)
    for name in ("checkout", "precondition", "build", "bundle", "host_suite"):
        skipped = f"stage {name} skipped reason=--skip-build"
        assert any(line.endswith(skipped) for line in lines), name
    assert not any(line.endswith("stage build started") for line in lines)
    assert precondition[1]["BENCH_SKIP_BUILD"] == "true"
    assert target_env["BENCH_SKIP_BUILD"] == "true"


def test_the_hooks_run_in_the_tree_of_their_part(tmp_path):
    layer = make_layer(
        tmp_path,
        precondition="sh pre.sh",
        extra=lambda origin: (origin / "pre.sh").write_text(f'echo "$PWD" >> {tmp_path}/trees\n'),
    )

    run_all(tmp_path, layer)

    seen = (tmp_path / "trees").read_text().split()
    assert [os.path.realpath(p) for p in seen] == [
        os.path.realpath(layer.builder),
        os.path.realpath(layer.tree),
    ]


def test_a_real_pytest_subprocess_clears_addopts(tmp_path):
    def addopts(origin):
        ini = '[tool.pytest.ini_options]\naddopts = "--no-such-option"\n'
        (origin / "pyproject.toml").write_text(ini)

    run_all(tmp_path, make_layer(tmp_path, extra=addopts))


def test_run_suite_raises_bench_failure_when_pytest_itself_faults(tmp_path):
    with pytest.raises(errors.BenchFailure, match="pytest exited"):
        run_all(tmp_path, make_layer(tmp_path), args=["--no-such-flag"])


def test_a_fixture_setup_error_is_a_bench_failure_not_a_candidate_failure(tmp_path):
    def broken(origin):
        (origin / "target_suite" / "test_one.py").write_text(
            "import pytest\n\n"
            "@pytest.fixture\n"
            "def broken():\n"
            "    raise RuntimeError('board unreachable')\n\n"
            "def test_one(broken):\n"
            "    pass\n"
        )

    with pytest.raises(errors.BenchFailure, match="pytest exited"):
        run_all(tmp_path, make_layer(tmp_path, extra=broken))


def test_hook_output_and_every_marker_land_in_bench_log_in_order(tmp_path, capsys):
    layer = make_layer(tmp_path, precondition="echo precondition-output")

    run_all(tmp_path, layer)

    assert capsys.readouterr() == ("", "")
    log_text = next((tmp_path / "records").rglob("bench.log")).read_text()
    assert "precondition-output" in log_text
    first = next(line for line in log_text.splitlines() if line.startswith("bench: "))
    assert re.match(r"^bench: \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\+00:00 ", first)
    lines = [
        re.sub(r"^bench: \S+ ", "", line)
        for line in log_text.splitlines()
        if line.startswith("bench: ")
    ]
    builder_checkout = f"stage checkout passed sha={layer.sha}"
    board_checkout = f"stage board_checkout passed sha={layer.sha}"
    assert re.fullmatch(
        rf"run started kind=test ref=HEAD pid={os.getpid()} name=hand-zero-1-{layer.sha[:7]}",
        lines[0],
    )
    assert lines[1:] == [
        "stage checkout started",
        builder_checkout,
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
        "stage board_checkout started",
        board_checkout,
        "stage board_precondition started",
        "stage board_precondition passed",
        "stage target_suite started",
        "test queued target_suite/test_one.py::test_one",
        "test started target_suite/test_one.py::test_one",
        "stage target_suite passed",
        "run passed",
    ]


def test_begin_writes_the_run_folder_and_the_started_line_ending_in_the_pid_and_name(tmp_path):
    layer = make_layer(tmp_path)

    make_bench(tmp_path, layer).begin()

    name = f"hand-zero-1-{layer.sha[:7]}"
    assert marker_lines(tmp_path) == [
        f"run started kind=test ref=HEAD pid={os.getpid()} name={name}"
    ]


def test_run_started_line_carries_the_pr_number_when_one_is_given(tmp_path):
    layer = make_layer(tmp_path)

    name = f"ci-zero-1-{layer.sha[:7]}"
    make_bench(tmp_path, layer, kind="run", pr=7, name=name).begin()

    expected = f"run started kind=run ref=HEAD pr=7 pid={os.getpid()} name={name}"
    assert marker_lines(tmp_path) == [expected]


def test_a_pinned_sha_is_built_though_the_ref_now_names_another_commit(tmp_path):
    layer = make_layer(
        tmp_path,
        second_commit=True,
        precondition="sh pre.sh",
        extra=lambda origin: (origin / "pre.sh").write_text(
            f'printf %s "$BENCH_SHA" >> {tmp_path}/shas\n'
        ),
    )
    assert head_sha(layer.tree) != layer.sha

    run_all(tmp_path, layer)

    assert (tmp_path / "shas").read_text() == layer.sha * 2
    assert (layer.builder / "tracked.txt").read_text() == "one\n"
    assert (layer.tree / "tracked.txt").read_text() == "one\n"
    lines = marker_lines(tmp_path)
    assert lines[0].startswith("run started kind=test ref=HEAD pid=")
    assert f"stage checkout passed sha={layer.sha}" in lines
    assert f"stage board_checkout passed sha={layer.sha}" in lines
    assert lines[-1] == "run passed"


def recording_post(tmp_path):
    """Return `(post, calls)`; each call records its argument and the marker lines so far."""
    calls = []

    def post(outcome, run_dir):
        calls.append((outcome, marker_lines(tmp_path), run_dir))

    return post, calls


def test_a_passing_run_posts_none_in_a_posted_stage_before_run_passed(tmp_path):
    post, calls = recording_post(tmp_path)

    run_all(tmp_path, make_layer(tmp_path), post=post)

    assert len(calls) == 1
    assert calls[0][0] is None
    assert calls[0][1][-1] == "stage posted started"
    assert calls[0][2].parent == tmp_path / "records", "post is given the run's own folder"
    assert (calls[0][2] / "bench.log").is_file()
    assert marker_lines(tmp_path)[-4:] == [
        "stage target_suite passed",
        "stage posted started",
        "stage posted passed",
        "run passed",
    ]


def test_a_failure_in_the_builders_stages_posts_the_failure_then_reraises_after_run_failed(
    tmp_path,
):
    layer = make_layer(tmp_path, passing=(False, True))
    post, calls = recording_post(tmp_path)

    with pytest.raises(errors.CandidateFailure, match="host_suite failed") as raised:
        run_all(tmp_path, layer, post=post)

    assert len(calls) == 1
    assert calls[0][0] is raised.value
    assert marker_lines(tmp_path)[-3:] == [
        "stage posted started",
        "stage posted passed",
        "run failed",
    ]


def test_the_builders_stages_post_nothing_when_they_pass(tmp_path):
    layer = make_layer(tmp_path)
    post, calls = recording_post(tmp_path)
    bench = make_bench(tmp_path, layer)
    bench.begin()

    bench.build_stages(layer.partial, post=post)

    assert calls == []


def test_a_target_suite_failure_posts_the_failure_then_reraises_after_run_failed(tmp_path):
    layer = make_layer(tmp_path, passing=(True, False))
    post, calls = recording_post(tmp_path)

    with pytest.raises(errors.CandidateFailure, match="target_suite failed") as raised:
        run_all(tmp_path, layer, post=post)

    assert len(calls) == 1
    assert calls[0][0] is raised.value
    assert calls[0][1][-1] == "stage posted started"
    lines = marker_lines(tmp_path)
    assert lines[-3:] == ["stage posted started", "stage posted passed", "run failed"]


def test_stage_names_are_fixed_regardless_of_the_configured_suite_paths(tmp_path):
    layer = make_layer(tmp_path, host_suite="suites/host", target_suite="suites/target")

    run_all(tmp_path, layer)

    stages = [
        line for line in log_lines(tmp_path) if line.startswith("bench: ") and " stage " in line
    ]
    assert any(line.endswith("stage host_suite started") for line in stages)
    assert any(line.endswith("stage target_suite started") for line in stages)
    assert not any("suites/host" in line or "suites/target" in line for line in stages)


def test_a_keyboardinterrupt_during_a_hook_is_an_error_and_reraises(monkeypatch, tmp_path):
    layer = make_layer(tmp_path)
    real_run = subprocess.run

    def fake_run(command, **kwargs):
        if command == "true":
            raise KeyboardInterrupt
        return real_run(command, **kwargs, timeout=30)

    monkeypatch.setattr(bench_test.subprocess, "run", fake_run)
    bench = make_bench(tmp_path, layer)
    bench.begin()

    with pytest.raises(KeyboardInterrupt):
        bench.build_stages(layer.partial)

    lines = log_lines(tmp_path)
    assert any(line.endswith("stage precondition error reason=KeyboardInterrupt") for line in lines)
    assert lines[-1].endswith("run error")


def test_suite_records_land_in_the_run_folder_and_nowhere_else(tmp_path):
    layer = make_layer(tmp_path)

    run_all(tmp_path, layer)

    run_dir = next((tmp_path / "records").rglob("bench.log")).parent
    for stage in ("host_suite", "target_suite"):
        assert (run_dir / stage / "report.jsonl").is_file()
        assert (run_dir / stage / "run.json").is_file()
    assert [p.name for p in (tmp_path / "records").iterdir()] == [run_dir.name]
    assert sorted(p.name for p in run_dir.iterdir()) == ["bench.log", "host_suite", "target_suite"]


_MARKER = r"bench: \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\+00:00 "


def _marked_target_suite(origin):
    target = origin / "target_suite"
    (target / "conftest.py").write_text(
        "import pytest\n"
        "@pytest.fixture(scope='session')\n"
        "def installs_candidate(bench_candidate):\n"
        "    return bench_candidate\n"
        "@pytest.fixture(scope='session')\n"
        "def plain_fixture():\n"
        "    return 1\n"
    )
    (target / "test_one.py").unlink()
    (target / "test_marked.py").write_text(
        "def test_prints(installs_candidate, plain_fixture):\n"
        "    print('distinctive-output-line')\n"
        "def test_second():\n"
        "    pass\n"
    )


def test_a_suite_writes_queued_setup_and_started_markers_around_its_live_output(tmp_path):
    run_all(tmp_path, make_layer(tmp_path, extra=_marked_target_suite))

    lines = log_lines(tmp_path)
    begin = next(i for i, line in enumerate(lines) if line.endswith("stage target_suite started"))
    end = next(i for i, line in enumerate(lines) if line.endswith("stage target_suite passed"))
    section = lines[begin:end]
    marks = [re.sub(rf"^{_MARKER}", "", line) for line in section if re.match(rf"^{_MARKER}", line)]
    queued = [m for m in marks if m.startswith("test queued ")]
    assert [q.rsplit("::", 1)[1] for q in queued] == ["test_prints", "test_second"]
    assert [m for m in marks if m.startswith("setup ")] == ["setup installs_candidate started"]
    prints_id = queued[0].split(" ", 2)[2]
    started = [m for m in marks if m.startswith("test started ")]
    assert started[0] == f"test started {prints_id}"
    started_at = next(
        i for i, line in enumerate(section) if line.endswith(f"test started {prints_id}")
    )
    assert section.index("distinctive-output-line") > started_at
    first_queued = next(i for i, line in enumerate(section) if " test queued " in line)
    setup_at = next(i for i, line in enumerate(section) if " setup " in line)
    assert first_queued < setup_at < started_at


def test_a_post_that_raises_ends_the_log_with_posted_error_then_run_error_and_propagates(
    tmp_path,
):
    def post(outcome, run_dir):
        raise OSError("github unreachable")

    with pytest.raises(OSError, match="github unreachable"):
        run_all(tmp_path, make_layer(tmp_path), post=post)

    lines = marker_lines(tmp_path)
    assert lines[-3] == "stage posted started"
    assert lines[-2].startswith("stage posted error")
    assert lines[-1] == "run error"


def test_a_bench_failure_is_never_posted_and_ends_the_log_with_run_error(tmp_path):
    layer = make_layer(tmp_path, precondition="exit 9")
    post, calls = recording_post(tmp_path)
    bench = make_bench(tmp_path, layer)
    bench.begin()

    with pytest.raises(errors.BenchFailure, match="precondition exited 9"):
        bench.build_stages(layer.partial)

    assert calls == []
    lines = marker_lines(tmp_path)
    assert not any(line.startswith("stage posted") for line in lines)
    assert lines[-1] == "run error"
