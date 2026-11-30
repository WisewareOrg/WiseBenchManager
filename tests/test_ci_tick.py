"""`bench run`, the CI tick: one merge-queue read, a run per CI board per unanswered entry.

GitHub is the only thing faked: `Check`'s three calls are replaced on the class. The runs the tick
starts are real processes, seen in labgrid's builder line, which the test holds so they only wait.
"""

import subprocess
import sys

import pytest
from helpers import BOARD, MACHINE, add_settings, run_unit_settings, settings_file
from labgrid_helpers import eventually
from toy import name_of

from wisebench import cli
from wisebench.check import Check

PI3 = "raspberrypi3"
CHECK = "bench-pipeline"
SETTINGS = f"""
[github]
repo = "acme/layer"
app_id = 7
private_key = "/outside/app.pem"
check = "{CHECK}"
"""
FIRST = "a1b2c3d" + "0" * 33
SECOND = "b2c3d4e" + "0" * 33


def entry(pr, sha, *checks):
    """One merge-queue entry as `Check.merge_queue` returns it."""
    return {"pr": pr, "title": f"PR {pr}", "sha": sha, "checks": list(checks)}


class GitHub:
    """What GitHub says and what the tick said back; `events` is in the order they happened."""

    def __init__(self, monkeypatch):
        self.entries, self.events = [], []
        self.read_error = self.start_error = None
        self.issued, self.pids = {}, []
        monkeypatch.setattr(Check, "__init__", self._init)
        monkeypatch.setattr(Check, "merge_queue", lambda check: self._merge_queue(check))
        monkeypatch.setattr(Check, "start", lambda check, sha: self._start(check, sha))
        monkeypatch.setattr(
            Check,
            "complete",
            lambda check, *args: self._complete(check, *args),
        )
        real_popen = subprocess.Popen

        def popen(command, *args, **kwargs):
            if command[0] == sys.executable:
                self.events.append(("run", tuple(command), None))
            elif "fetch" in command:
                self.events.append(("fetch", None, None))
            process = real_popen(command, *args, **kwargs)
            if command[0] == sys.executable:
                self.pids.append(process.pid)
            return process

        monkeypatch.setattr(subprocess, "Popen", popen)

    @staticmethod
    def _init(check, repo, app_id, private_key, name):
        check.test_name = name

    def _merge_queue(self, check):
        self.events.append(("read", check.test_name, None))
        if self.read_error:
            raise self.read_error
        return [dict(each) for each in self.entries]

    def _start(self, check, sha):
        self.events.append(("start", check.test_name, sha))
        if self.start_error:
            raise self.start_error
        self.issued[(check.test_name, sha)] = len(self.events)
        return self.issued[(check.test_name, sha)]

    def _complete(self, check, check_id, conclusion, title, summary):
        self.events.append(("complete", check.test_name, conclusion))

    def seen(self, kind):
        return [event for event in self.events if event[0] == kind]

    def answered(self):
        """Make every check the tick started show on its entry, as GitHub would."""
        for each in self.entries:
            for _, name, sha in self.seen("start"):
                if sha == each["sha"] and name not in each["checks"]:
                    each["checks"].append(name)


@pytest.fixture
def tick(bench, monkeypatch, systemctl):
    """The bench with two CI boards (Zero W, Pi 3A+) and a Zero W that is not CI; the builder held.

    Returns:
        types.SimpleNamespace: `bench`, `github`, `run` (one tick, its exit code).
    """
    add_settings(SETTINGS)
    add_settings(run_unit_settings())
    bench.add_board("pi3a", PI3, ci=True)
    bench.add_board("prod", MACHINE)
    bench.coordinator.acquire("build", "interactive")
    github = GitHub(monkeypatch)

    class Tick:
        pass

    made = Tick()
    made.bench, made.github = bench, github
    made.systemctl = systemctl
    made.run = lambda: cli.main(["run"])
    return made


def waiting(tick):
    return set(tick.bench.waiting("build"))


def names(*pairs):
    return {name_of("ci", board, sha) for board, sha in pairs}


def test_one_tick_reads_the_merge_queue_once_however_many_ci_boards_there_are(tick):
    tick.github.entries = [entry(1, FIRST)]

    assert tick.run() == 0

    assert len(tick.github.seen("read")) == 1


def test_it_starts_a_ci_run_per_ci_board_per_entry_and_none_for_a_board_that_is_not_ci(tick):
    tick.github.entries = [entry(1, FIRST), entry(2, SECOND)]

    assert tick.run() == 0

    wanted = names((BOARD, FIRST), (BOARD, SECOND), ("pi3a", FIRST), ("pi3a", SECOND))
    eventually(lambda: waiting(tick) == wanted, "a run per CI board per entry waits for build")


def test_a_ci_run_waits_at_priority_minus_2(tick):
    tick.github.entries = [entry(1, FIRST)]

    tick.run()

    name = name_of("ci", BOARD, FIRST)
    eventually(lambda: tick.bench.reservation(name), "the run has a reservation")
    assert tick.bench.reservation(name)["prio"] == -2.0


def test_an_entry_that_carries_a_types_check_is_skipped_for_that_type_only(tick):
    tick.github.entries = [entry(1, FIRST, f"{CHECK} ({MACHINE})"), entry(2, SECOND)]

    assert tick.run() == 0

    wanted = names((BOARD, SECOND), ("pi3a", FIRST), ("pi3a", SECOND))
    eventually(lambda: waiting(tick) == wanted, "only the unanswered pairs start")
    assert {(name, sha) for _, name, sha in tick.github.seen("start")} == {
        (f"{CHECK} ({MACHINE})", SECOND),
        (f"{CHECK} ({PI3})", FIRST),
        (f"{CHECK} ({PI3})", SECOND),
    }


def test_the_check_is_posted_in_progress_before_its_run_starts(tick):
    tick.github.entries = [entry(1, FIRST), entry(2, SECOND)]

    tick.run()

    starts = runs = 0
    for kind, _, _ in tick.github.events:
        starts += kind == "start"
        runs += kind == "run"
        assert runs <= starts, tick.github.events
    assert starts == runs == 4


def test_a_second_tick_starts_nothing_for_entries_whose_checks_are_now_answered(tick):
    tick.github.entries = [entry(1, FIRST), entry(2, SECOND)]
    tick.run()
    eventually(lambda: len(waiting(tick)) == 4, "four runs wait")
    tick.github.answered()
    before = list(tick.github.events)

    assert tick.run() == 0

    assert [e for e in tick.github.events[len(before) :] if e[0] in ("start", "run")] == []
    assert len(waiting(tick)) == 4


def test_an_entry_github_has_not_built_yet_starts_nothing(tick):
    tick.github.entries = [entry(1, None)]

    assert tick.run() == 0

    assert tick.github.seen("start") == []
    assert tick.github.seen("run") == []


def test_a_ci_board_that_is_disabled_starts_no_run(tick):
    tick.github.entries = [entry(1, FIRST)]
    (tick.bench.boards["pi3a"] / "records" / "DISABLED").write_text("stamp\nreason\n")

    tick.run()

    eventually(lambda: waiting(tick) == names((BOARD, FIRST)), "only the enabled board starts")
    assert {name for _, name, _ in tick.github.seen("start")} == {f"{CHECK} ({MACHINE})"}


def test_a_ci_board_without_its_env_yaml_starts_no_run(tick):
    tick.github.entries = [entry(1, FIRST)]
    (tick.bench.boards["pi3a"] / "env.yaml").unlink()

    tick.run()

    eventually(lambda: waiting(tick) == names((BOARD, FIRST)), "only the board with access starts")
    assert {name for _, name, _ in tick.github.seen("start")} == {f"{CHECK} ({MACHINE})"}


def failed_tick_changes_nothing(tick, capsys, reason):
    assert tick.run() != 0
    assert reason in capsys.readouterr().err
    assert not list((tick.bench.root / "boards").glob("*/records/DISABLED"))
    assert tick.bench.systemctl_calls() == []
    assert not [c for c in tick.systemctl.calls if c[2] in ("stop", "start")]


def test_a_failed_merge_queue_read_exits_nonzero_with_the_reason_and_changes_nothing(tick, capsys):
    tick.github.entries = [entry(1, FIRST)]
    tick.github.read_error = RuntimeError("github is down")

    failed_tick_changes_nothing(tick, capsys, "github is down")

    assert tick.github.seen("start") == []
    assert tick.github.seen("run") == []
    assert waiting(tick) == set()


def test_a_failed_check_post_exits_nonzero_with_the_reason_and_starts_no_run(tick, capsys):
    (tick.bench.boards["pi3a"] / "env.yaml").unlink()
    tick.github.entries = [entry(1, FIRST)]
    tick.github.start_error = RuntimeError("cannot post the check")

    failed_tick_changes_nothing(tick, capsys, "cannot post the check")

    assert tick.github.seen("run") == []
    assert waiting(tick) == set()


def test_a_run_that_cannot_be_started_exits_nonzero_with_the_reason_and_changes_nothing(
    tick, capsys, monkeypatch
):
    (tick.bench.boards["pi3a"] / "env.yaml").unlink()
    tick.github.entries = [entry(1, FIRST)]

    def refuse(command, *args, **kwargs):
        if command[0] == sys.executable:
            raise OSError("cannot start a process")
        return real_popen(command, *args, **kwargs)

    real_popen = subprocess.Popen
    monkeypatch.setattr(subprocess, "Popen", refuse)

    failed_tick_changes_nothing(tick, capsys, "cannot start a process")


def test_settings_without_a_github_table_end_the_tick_with_a_non_zero_exit_naming_why(tick, capsys):
    settings = settings_file()
    settings.write_text(settings.read_text().replace(SETTINGS, ""))
    tick.github.entries = [entry(1, FIRST)]

    assert tick.run() != 0

    assert "github" in capsys.readouterr().err
    assert tick.github.seen("run") == []


def parsed(command):
    """What the CLI's own parser reads from a started run's command line."""
    own = list(command[command.index("wisebench.cli") + 1 :])
    own = own[: own.index("--")] if "--" in own else own
    return cli.parser().parse_args(own)


def test_each_run_carries_the_check_id_start_returned_and_its_entrys_pr(tick):
    tick.github.entries = [entry(11, FIRST), entry(12, SECOND)]
    prs = {FIRST: 11, SECOND: 12}
    machines = {BOARD: MACHINE, "pi3a": PI3}

    tick.run()

    commands = [command for _, command, _ in tick.github.seen("run")]
    assert len(commands) == 4
    for command in commands:
        run = parsed(command)
        name = f"{CHECK} ({machines[run.board]})"
        assert run.check_id == tick.github.issued[(name, run.sha)], command
        assert run.pr == prs[run.sha], command
        assert run.kind == "run", command


def test_a_runs_name_ends_in_the_pid_of_the_process_the_tick_started(tick):
    tick.github.entries = [entry(1, FIRST)]

    tick.run()

    eventually(lambda: len(tick.bench.coordinator.waiting("build")) == 2, "both runs wait")
    pids = {int(name.rsplit("-", 1)[1]) for name in tick.bench.coordinator.waiting("build")}
    assert pids == set(tick.github.pids)
