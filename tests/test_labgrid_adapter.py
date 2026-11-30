"""`labgrid_adapter.Place` against a real coordinator: lines by priority, holding, cancelling."""

import os
import subprocess
import sys
from pathlib import Path

import pytest
from labgrid_helpers import eventually


def Place(name):
    """`labgrid_adapter.Place`, imported when a test builds one so each test fails on its own."""
    from wisebench.labgrid_adapter import Place as adapter_place

    return adapter_place(name)


WAITER = Path(__file__).parent / "adapter_waiter.py"


@pytest.fixture
def lab(coordinator, tmp_path, monkeypatch):
    """The coordinator with a `build` place and a `zero-1` place; waiters it started are killed."""
    coordinator.create_place("build")
    coordinator.create_place("zero-1", machine="raspberrypi0-wifi", ci="yes")
    started = []

    class Lab:
        def __init__(self):
            self.coordinator = coordinator
            self.tmp = tmp_path

        def wait_in_line(self, place, name, priority):
            """Start a process named `name` waiting for `place`; returns (process, log, release)."""
            log, release = self.tmp / f"{name}.log", self.tmp / f"{name}.release"
            process = subprocess.Popen(
                [sys.executable, str(WAITER), place, str(priority), str(log), str(release)],
                env={**os.environ, "LG_USERNAME": name},
            )
            started.append(process)
            return process, log, release

        def in_line(self, place, name, priority):
            """As `wait_in_line`, once the coordinator lists `name` as waiting or holding."""
            found = self.wait_in_line(place, name, priority)
            eventually(
                lambda: name in coordinator.waiting(place) or coordinator.holder(place) == name,
                f"{name} is in the line of {place}",
            )
            return found

    yield Lab()
    for process in started:
        process.kill()
        process.wait()


def text(log):
    return log.read_text().split() if log.exists() else []


def test_tags_are_the_places_tags(lab):
    assert Place("zero-1").tags() == {"machine": "raspberrypi0-wifi", "ci": "yes"}


def test_a_place_nobody_holds_has_no_holder(lab):
    assert Place("build").holder() is None


def test_the_holder_is_the_name_the_holder_gave_as_its_username(lab):
    lab.coordinator.acquire("build", "hand-zero-1-1234567")
    assert Place("build").holder() == "hand-zero-1-1234567"


def test_holding_a_free_place_holds_it_under_lg_username_and_releases_it_after(lab, monkeypatch):
    monkeypatch.setenv("LG_USERNAME", "hand-zero-1-aaaaaaa")
    place = Place("zero-1")

    with place.hold(-1):
        assert lab.coordinator.holder("zero-1") == "hand-zero-1-aaaaaaa"
        assert place.holder() == "hand-zero-1-aaaaaaa"

    assert lab.coordinator.holder("zero-1") is None
    assert lab.coordinator.reservations() == []


def test_holding_is_released_and_the_reservation_cancelled_when_the_body_raises(lab, monkeypatch):
    monkeypatch.setenv("LG_USERNAME", "hand-zero-1-bbbbbbb")

    with pytest.raises(RuntimeError, match="boom"), Place("zero-1").hold(-1):
        raise RuntimeError("boom")

    assert lab.coordinator.holder("zero-1") is None
    assert lab.coordinator.reservations() == []


def test_holding_a_place_someone_holds_waits_until_it_is_released(lab):
    lab.coordinator.acquire("build", "interactive")
    process, log, release = lab.in_line("build", "hand-zero-1-ccccccc", -1)

    assert text(log) == []
    lab.coordinator.release("build", "interactive")

    eventually(lambda: text(log) == ["got"], "the waiter holds build once it is free")
    assert lab.coordinator.holder("build") == "hand-zero-1-ccccccc"
    release.touch()
    process.wait(15)
    assert lab.coordinator.holder("build") is None


def test_the_waiting_reservation_carries_the_priority_it_was_asked_for(lab):
    lab.coordinator.acquire("build", "interactive")
    lab.in_line("build", "ci-zero-1-ddddddd", -2)

    assert lab.coordinator.reservation_of("ci-zero-1-ddddddd")["prio"] == -2.0


def test_the_line_serves_priority_0_then_minus_1_then_minus_2_and_each_by_age(lab):
    lab.coordinator.acquire("build", "interactive")
    order = [
        ("ci-zero-1-1111111", -2),
        ("hand-zero-1-2222222", -1),
        ("agent-3333333", 0),
        ("hand-prod-4444444", -1),
        ("ci-pi3a-5555555", -2),
        ("agent-6666666", 0),
    ]
    waiters = {name: lab.in_line("build", name, priority) for name, priority in order}
    served = [
        "agent-3333333",
        "agent-6666666",
        "hand-zero-1-2222222",
        "hand-prod-4444444",
        "ci-zero-1-1111111",
        "ci-pi3a-5555555",
    ]

    assert Place("build").waiters() == served

    lab.coordinator.release("build", "interactive")
    for index, name in enumerate(served):
        process, log, release = waiters[name]
        eventually(lambda log=log: text(log) == ["got"], f"{name} is served in turn {index}")
        assert lab.coordinator.holder("build") == name
        for later in served[index + 1 :]:
            assert text(waiters[later][1]) == []
        release.touch()
        process.wait(15)


def test_waiters_excludes_the_holder_and_is_empty_for_a_free_place(lab):
    assert Place("build").waiters() == []
    lab.coordinator.acquire("build", "interactive")
    assert Place("build").waiters() == []
    lab.in_line("build", "hand-zero-1-7777777", -1)
    assert Place("build").waiters() == ["hand-zero-1-7777777"]


def test_waiters_lists_only_the_line_of_that_place(lab):
    lab.coordinator.acquire("build", "interactive")
    lab.coordinator.acquire("zero-1", "interactive")
    lab.in_line("build", "hand-zero-1-8888888", -1)
    lab.in_line("zero-1", "ci-zero-1-9999999", -2)

    assert Place("build").waiters() == ["hand-zero-1-8888888"]
    assert Place("zero-1").waiters() == ["ci-zero-1-9999999"]


def test_cancel_of_a_waiter_returns_true_and_removes_its_reservation(lab):
    lab.coordinator.acquire("build", "interactive")
    lab.in_line("build", "hand-zero-1-aaaaaa1", -1)

    assert Place("build").cancel("hand-zero-1-aaaaaa1") is True

    eventually(lambda: Place("build").waiters() == [], "the waiter is out of the line")
    assert lab.coordinator.reservation_of("hand-zero-1-aaaaaa1") is None


def test_cancel_of_a_name_that_waits_for_nothing_returns_false_and_cancels_nobody_else(lab):
    lab.coordinator.acquire("build", "interactive")
    lab.in_line("build", "hand-zero-1-bbbbbb2", -1)

    assert Place("build").cancel("hand-zero-1-nothere") is False

    assert Place("build").waiters() == ["hand-zero-1-bbbbbb2"]


def test_cancel_does_not_release_the_holder(lab):
    lab.coordinator.acquire("build", "interactive")
    assert Place("build").cancel("interactive") is False
    assert lab.coordinator.holder("build") == "interactive"


def test_a_waiter_whose_reservation_is_cancelled_sees_it_and_ends_having_held_nothing(lab):
    lab.coordinator.acquire("build", "interactive")
    process, log, _ = lab.in_line("build", "hand-zero-1-cccccc3", -1)

    Place("build").cancel("hand-zero-1-cccccc3")

    assert process.wait(15) == 0
    assert text(log) == ["cancelled"]
    assert lab.coordinator.holder("build") == "interactive"
    lab.coordinator.release("build", "interactive")
    assert lab.coordinator.holder("build") is None


def test_a_cancelled_hold_raises_cancelled_which_is_not_a_bench_failure():
    from wisebench.labgrid_adapter import Cancelled

    from wisebench.bench_test import BenchFailure

    assert issubclass(Cancelled, Exception)
    assert not issubclass(Cancelled, BenchFailure)
