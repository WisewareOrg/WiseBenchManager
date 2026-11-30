"""`Place`: tags and holding, against a scripted `labgrid-client`."""

import subprocess

import pytest

from wisebench.bench_test import BenchFailure
from wisebench.places import Place

SHOW = """\
  tags: ci=yes, machine=raspberrypi0-wifi
  matches:
  acquired: None
"""


def _verb(args):
    return next(a for a in args if not a.startswith("-") and a != "zero-1")


class FakeClient:
    """Records each `labgrid-client` call's arguments and answers from a script."""

    def __init__(self, monkeypatch):
        self.calls = []
        self.fail = set()
        self.out = {"show": SHOW, "reserve": "export LG_TOKEN=tok123\n"}
        real = subprocess.run

        def run(command, *args, **kwargs):
            if "labgrid.remote.client" not in command:
                return real(command, *args, **kwargs)
            self.calls.append(command[3:])
            verb = _verb(command[3:])
            if verb in self.fail:
                raise subprocess.CalledProcessError(1, command, "", f"{verb} refused\n")
            return subprocess.CompletedProcess(command, 0, self.out.get(verb, ""), "")

        monkeypatch.setattr(subprocess, "run", run)

    @property
    def verbs(self):
        return [_verb(c) for c in self.calls]


@pytest.fixture
def client(monkeypatch):
    return FakeClient(monkeypatch)


def test_tags_reads_the_places_tags(client):
    assert Place("zero-1").tags() == {"ci": "yes", "machine": "raspberrypi0-wifi"}


def test_a_place_with_no_tags_has_none(client):
    client.out["show"] = "  matches:\n"
    assert Place("zero-1").tags() == {}


def test_hold_reserves_at_the_priority_by_name_then_acquires_then_releases_and_cancels(client):
    with Place("zero-1").hold(-1):
        assert client.verbs == ["reserve", "acquire"]
    assert client.calls[0] == ["reserve", "--wait", "--shell", "--prio=-1", "name=zero-1"]
    assert client.calls[2:] == [["-p", "zero-1", "release"], ["cancel-reservation", "tok123"]]


def test_hold_releases_when_the_body_raises(client):
    with pytest.raises(RuntimeError), Place("zero-1").hold(0):
        raise RuntimeError("suite")
    assert client.verbs == ["reserve", "acquire", "release", "cancel-reservation"]


def test_a_failed_acquire_still_cancels_the_reservation_and_releases_nothing(client):
    client.fail.add("acquire")
    with (
        pytest.raises(BenchFailure, match="-p zero-1 acquire: acquire refused"),
        Place("zero-1").hold(0),
    ):
        pass
    assert client.verbs == ["reserve", "acquire", "cancel-reservation"]


def test_a_failed_reserve_is_a_bench_failure(client):
    client.fail.add("reserve")
    with pytest.raises(BenchFailure, match="reserve"), Place("zero-1").hold(0):
        pass


def test_release_stale_releases_only_a_hold_under_the_boards_own_name(client, monkeypatch):
    monkeypatch.setenv("LG_HOSTNAME", "buildhost")
    Place("zero-1").release_stale()
    assert client.calls == [["-p", "zero-1", "release-from", "buildhost/zero-1"]]


def test_labgrid_unreachable_is_a_bench_failure(client):
    client.fail.add("show")
    with pytest.raises(BenchFailure):
        Place("zero-1").tags()
