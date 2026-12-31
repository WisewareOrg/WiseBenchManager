import base64
import json
import os
import pickle
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from build_records import cli, record  # noqa: E402

FIXTURE = Path(__file__).parent / "fixtures" / "build"
MACHINE = "boardx"
BUILDNAME = "20260101000100"
EXPECTED_CHAIN = [
    "xz.do_fetch", "core-image-base.do_rootfs", "core-image-base.do_flush_pseudodb", "core-image-base.do_image_qa",
    "core-image-base.do_image", "core-image-base.do_rootfs_wicenv", "core-image-base.do_image_wic", "core-image-base.do_image_complete",
    "core-image-base.do_populate_lic_deploy",
]


def git(directory: Path, *args: str) -> None:
    env = {**os.environ, "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.invalid", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.invalid"}
    subprocess.run(["git", "-C", str(directory), *args], check=True, capture_output=True, env=env)


class Base(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.tmp, True)
        self.build = self.tmp / "build"
        shutil.copytree(FIXTURE, self.build)
        self.out = self.tmp / "records" / f"build-{MACHINE}.json"

    def run_cli(self, *argv, strict=True):
        return cli.main([*argv, "--build-dir", str(self.build), "--machine", MACHINE, "--out", str(self.out), *(["--strict"] if strict else [])])

    def read(self):
        return json.loads(self.out.read_text())


class Call(Base):
    def setUp(self):
        super().setUp()
        self.call = record.call_record(next((self.build / f"tmp-{MACHINE}/log/eventlog").glob("*.json")), self.build, MACHINE, self.build / "buildhistory")

    def test_takes_ten_settings_and_nothing_else_of_the_environment(self):
        self.assertEqual(sorted(self.call["settings"]), sorted(["MACHINE", "DISTRO", "DISTRO_VERSION", "DISTRO_CODENAME", "BUILDNAME", "BB_VERSION", "BB_NUMBER_THREADS", "PARALLEL_MAKE", "TUNE_PKGARCH", "TARGET_SYS"]))
        self.assertEqual(self.call["settings"]["BUILDNAME"], BUILDNAME)
        self.assertNotIn("must not be copied", json.dumps(self.call))
        self.assertNotIn("/home/ci", json.dumps(self.call))

    def test_tasks_restored_cache_and_outcome(self):
        self.assertEqual(self.call["outcome"], "succeeded")
        self.assertEqual(self.call["targets"], ["proj-image:do_build"])
        self.assertEqual(len(self.call["tasks"]), 15)
        self.assertEqual(sum(self.call["restored"].values()), 5)
        self.assertEqual(self.call["sstate"], {"wanted": 40, "local": 30, "mirrors": 4, "missed": 6, "current": 100})
        self.assertTrue(all(r[3] <= r[4] for r in self.call["tasks"]))

    def test_the_longest_chain_steps_back_to_the_dependency_that_ended_last(self):
        self.assertEqual([f"{r}.do_{t}" for r, t, *_ in self.call["chain"]], EXPECTED_CHAIN)
        times = [(s, e) for *_, s, e in self.call["chain"]]
        self.assertEqual(times, sorted(times))

    def test_processor_memory_and_writes_come_from_buildstats(self):
        row = next(r for r in self.call["tasks"] if r[0] == "core-image-base" and r[2] == "rootfs")
        columns = dict(zip(self.call["task_columns"], row))
        self.assertGreater(columns["cpu_ms"], 0)
        self.assertGreater(columns["rss_kib"], 0)
        self.assertIsNotNone(columns["written_bytes"])

    def test_issues_are_unique_counted_and_joined_to_their_task(self):
        host = next(i for i in self.call["issues"] if "Host distribution" in i["message"])
        self.assertEqual(host["count"], 2)
        qa = next(i for i in self.call["issues"] if "QA Issue" in i["message"])
        self.assertIsNotNone(qa["recipe"])
        self.assertEqual(len(self.call["issues"]), 2)

    def test_each_recipe_is_placed_in_its_layer_by_where_its_file_lives(self):
        layers = self.call["recipe_layers"]
        self.assertEqual(layers["core-image-base"], "meta")
        self.assertTrue(all(layers.values()))

    def test_load_is_per_five_seconds(self):
        self.assertEqual(self.call["load"]["bucket_s"], 5)
        self.assertGreater(len(self.call["load"]["tasks"]), 0)


class Safety(Base):
    def test_a_pickle_naming_a_function_runs_nothing(self):
        marker = self.tmp / "marker"

        class Evil:
            def __reduce__(self):
                return (os.system, (f"touch {marker}",))

        evil = base64.encodebytes(pickle.dumps(Evil(), protocol=4)).decode()
        path = self.build / f"tmp-{MACHINE}/log/eventlog/20260101000200.json"
        path.write_text(json.dumps({"class": "bb.build.TaskStarted", "vars": evil}) + "\n" + json.dumps({"class": "bb.event.BuildStarted", "vars": evil}) + "\n")
        self.run_cli("collect")
        self.assertFalse(marker.exists())
        self.assertNotIn("bb", sys.modules)


class Command(Base):
    def test_a_broken_log_never_fails_the_build(self):
        (self.build / f"tmp-{MACHINE}/log/eventlog/20260101000300.json").write_text("{not json\n\x00\x01")
        self.assertEqual(self.run_cli("collect", strict=False), 0)
        self.assertTrue(self.out.exists())

    def test_a_fault_is_noted_in_the_record_and_the_command_still_succeeds(self):
        original = record.call_record
        record.call_record = lambda *a, **k: 1 / 0
        try:
            self.assertEqual(self.run_cli("collect", strict=False), 0)
        finally:
            record.call_record = original
        self.assertIn("ZeroDivisionError", self.read()["collector"]["errors"][0])

    def test_begin_sets_aside_earlier_calls_and_collect_is_repeatable(self):
        self.run_cli("begin")
        self.run_cli("collect", "--job", "j", "--number", "7")
        self.assertEqual(self.read()["calls"], [])
        shutil.copy(next((self.build / f"tmp-{MACHINE}/log/eventlog").glob("*.json")), self.build / f"tmp-{MACHINE}/log/eventlog/20260101000400.json")
        self.run_cli("collect", "--job", "j", "--number", "7")
        self.run_cli("collect", "--job", "j", "--number", "7")
        data = self.read()
        self.assertEqual([c["id"] for c in data["calls"]], ["20260101000400"])
        self.assertEqual((data["job"], data["number"], data["finished"]), ("j", 7, False))

    def test_the_final_call_records_the_result_and_the_image(self):
        image = self.tmp / "image.raucb"
        image.write_bytes(b"abc")
        self.run_cli("collect", "--final", "--result", "failed", "--image", str(image))
        data = self.read()
        self.assertEqual((data["finished"], data["result"]), (True, "failed"))
        self.assertEqual(data["image"], {"name": "image.raucb", "size": 3, "sha256": "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"})

    def test_a_call_that_found_nothing_to_do_is_an_answer_not_a_gap(self):
        lines = ['{"allvariables": {"MACHINE": {"v": "boardx"}, "BUILDNAME": {"v": "20260101000600"}}}']
        (self.build / f"tmp-{MACHINE}/log/eventlog/20260101000500.json").write_text("\n".join(lines) + "\n")
        self.run_cli("collect")
        empty = next(c for c in self.read()["calls"] if c["id"] == "20260101000500")
        self.assertEqual((empty["tasks"], empty["chain"], empty["outcome"]), ([], [], "unfinished"))


class History(Base):
    def setUp(self):
        super().setUp()
        self.history = self.build / "buildhistory"
        image = self.history / "images" / MACHINE / "glibc" / "proj-image"
        image.mkdir(parents=True)
        (image / "image-info.txt").write_text("DISTRO = x\nIMAGESIZE = 1234\n")
        (image / "installed-package-info.txt").write_text("libfoo libfoo foo 1.0 100\nbar bar bar 2.0 50\n")
        (image / "depends.dot").write_text('digraph depends {\n"bar" -> "libfoo"\n"bar" -> "ghost" [style=dotted]\n}\n')
        (self.history / "metadata-revs").write_text("meta = main:abc\n")
        (self.history / "packages" / "all-poky-linux" / "foo").mkdir(parents=True)
        (self.history / "packages" / "all-poky-linux" / "foo" / "latest").write_text('PN = "foo"\nLICENSE = MIT\n')
        git(self.history, "init", "-q")
        git(self.history, "add", "-A")
        git(self.history, "commit", "-q", "-m", f"Build {BUILDNAME} of x for machine {MACHINE}")

    def call(self):
        return record.call_record(next((self.build / f"tmp-{MACHINE}/log/eventlog").glob("*.json")), self.build, MACHINE, self.history)

    def test_reads_what_is_in_the_image(self):
        image = self.call()["image"]
        self.assertEqual(image["rootfs_kib"], 1234)
        self.assertEqual(image["packages"], [["libfoo", "foo", "1.0", 100], ["bar", "bar", "2.0", 50]])
        self.assertEqual(image["needs"], [[1, 0]])
        self.assertEqual(image["licences"], {"foo": "MIT"})

    def test_does_not_claim_what_a_later_call_overwrote(self):
        (self.history / "images" / MACHINE / "glibc" / "proj-image" / "image-info.txt").write_text("IMAGESIZE = 9\n")
        git(self.history, "commit", "-aq", "-m", "Build 20260101000900 of x")
        found = self.call()
        self.assertIsNone(found["image"])
        self.assertEqual(found["history"], "overwritten by a later call")


if __name__ == "__main__":
    unittest.main()


class Layers(unittest.TestCase):
    def test_the_layer_is_the_directory_above_recipes(self):
        from build_records.eventlog import layer_of

        self.assertEqual(layer_of("/b/../sources/poky/meta/recipes-core/images/core-image-base.bb"), "meta")
        self.assertEqual(layer_of("/b/../sources/meta-x/meta-x-core/recipes-core/a/a.bb"), "meta-x-core")
        self.assertEqual(layer_of("/b/../sources/meta-y/recipes-bsp/a.bb"), "meta-y")
        self.assertEqual(layer_of("/nowhere/a.bb"), "")
