"""`main`'s exit-code mapping for the CI tick and `bench status`."""

import pytest
from bench_host import MACHINE, BenchHost, GitHub, ToyLayer
from helpers import add_settings, run_unit_settings

from wisebench import bench_test, check, cli


@pytest.fixture
def ticking(bench_clone, coordinator, tmp_path, monkeypatch):
    """A bench with one CI board, `zero`, held by someone else, and GitHub's merge queue faked.

    Returns:
        bench_host.GitHub: The fake; set its `entries` to change the merge queue.
    """
    coordinator.create_place("build")
    coordinator.create_place("zero", machine=MACHINE, ci="yes")
    coordinator.hold("zero")
    layer = ToyLayer(tmp_path / "layer")
    bench = BenchHost(bench_clone.root, tmp_path, monkeypatch)
    bench.add_builder(layer)
    bench.add_board("zero", layer)
    bench.image(layer.sha).mkdir(parents=True)
    key = tmp_path / "app.pem"
    key.write_text("not-a-real-key")
    add_settings(
        f'[github]\nrepo = "acme/layer"\napp_id = 7\nprivate_key = "{key}"\ncheck = "bench"\n'
    )
    github = GitHub(monkeypatch)
    github.sha = layer.sha
    yield github
    bench.kill_jobs()


def test_main_run_returns_0_on_a_clean_cycle(ticking):
    """main returns 0 on a clean bench run cycle."""
    add_settings(run_unit_settings())
    assert cli.main(["run"]) == 0


def test_main_run_returns_2_on_any_exception(ticking, monkeypatch):
    """main returns 2 when a bench run cycle raises."""
    add_settings(run_unit_settings())

    def merge_queue(self):
        raise bench_test.BenchFailure("precondition exited 9")

    monkeypatch.setattr(check.Check, "merge_queue", merge_queue)
    assert cli.main(["run"]) == 2


def test_main_run_returns_2_when_the_settings_have_no_run_table(ticking):
    """main returns 2 for bench run when the bench's settings have no [run] table."""
    ticking.entries = [{"pr": 1, "title": "t", "sha": ticking.sha}]
    assert cli.main(["run"]) == 2


@pytest.fixture
def watched(monkeypatch):
    """Record `status.watch`'s calls, return 7 from it, and unset `LG_ENV`."""
    from wisebench import status

    calls = []

    def fake(*args, **kwargs):
        calls.append((args, kwargs))
        return 7

    monkeypatch.delenv("LG_ENV", raising=False)
    monkeypatch.setattr(status, "watch", fake)
    return calls


def test_main_status_watch_reaches_the_watch_loop_without_lg_env(watched, bench_clone):
    """`bench status --watch` skips `LG_ENV`, watches the clone's records and returns its code."""
    assert cli.main(["status", "--watch"]) == 7
    assert watched == [((bench_clone.root,), {})]


def test_main_status_without_watch_exits_2_asking_for_it(watched, capsys):
    """`bench status` alone is an argument error that names `--watch`."""
    with pytest.raises(SystemExit) as raised:
        cli.main(["status"])
    assert raised.value.code == 2
    err = capsys.readouterr().err
    assert "--watch" in err
    assert "invalid choice" not in err
    assert watched == []
