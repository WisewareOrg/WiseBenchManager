"""`main`'s exit-code mapping for the CI tick and `bench status`."""

import contextlib

import pytest
from bench_host import MACHINE, BenchHost, GitHub, ToyLayer
from helpers import add_settings, run_unit_settings

from wisebench import cli
from wisebench.lab import bench_test, check


class TestTheTick:
    """The tick's exit code, over one CI board, `zero`, held by someone else; GitHub faked."""

    @pytest.fixture(autouse=True)
    def _bench(self, bench_clone, coordinator, tmp_path, monkeypatch, capsys):
        self.monkeypatch, self.capsys = monkeypatch, capsys
        coordinator.create_place("build")
        coordinator.create_place("zero", machine=MACHINE, ci="yes")
        coordinator.hold("zero")
        layer = ToyLayer(tmp_path / "layer")
        self.sha = layer.sha
        bench = BenchHost(bench_clone.root, tmp_path, monkeypatch)
        bench.add_builder(layer)
        bench.add_board("zero", layer)
        bench.image(layer.sha).mkdir(parents=True)
        key = tmp_path / "app.pem"
        key.write_text("not-a-real-key")
        add_settings(
            f'[github]\nrepo = "acme/layer"\napp_id = 7\nprivate_key = "{key}"\ncheck = "bench"\n'
        )
        self.github = GitHub(monkeypatch)
        with contextlib.ExitStack() as cleanup:
            cleanup.callback(bench.kill_jobs)
            yield

    def test_main_run_returns_0_on_a_clean_cycle(self):
        """main returns 0 on a clean bench run cycle."""
        add_settings(run_unit_settings())

        ticked = cli.main(["run"])

        assert ticked == 0, f"a clean tick exits 0, not {ticked}"

    def test_main_run_returns_2_on_any_exception(self):
        """main returns 2 when a bench run cycle raises, naming why."""
        add_settings(run_unit_settings())

        def merge_queue(self):
            raise bench_test.BenchFailure("precondition exited 9")

        self.monkeypatch.setattr(check.Check, "merge_queue", merge_queue)

        ticked = cli.main(["run"])

        assert ticked == 2, f"a tick that raises exits 2, not {ticked}"
        err = self.capsys.readouterr().err
        assert err.startswith("BENCH ERROR: precondition exited 9"), f"it says why: {err!r}"

    def test_main_run_returns_2_when_the_settings_have_no_run_table(self):
        """main returns 2 for bench run when the bench's settings have no [run] table."""
        self.github.entries = [{"pr": 1, "title": "t", "sha": self.sha}]

        ticked = cli.main(["run"])

        assert ticked == 2, f"a tick with no [run] unit exits 2, not {ticked}"
        err = self.capsys.readouterr().err
        assert "[run] unit" in err, f"it names the missing [run] unit: {err!r}"


@pytest.fixture
def watched(monkeypatch):
    """Record `status.watch`'s calls, return 7 from it, and unset `LG_ENV`."""
    from wisebench.tui import status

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
