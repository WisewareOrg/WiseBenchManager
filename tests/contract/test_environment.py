"""The candidate's environment against uv and mise: `Candidate.run` makes each tree's own locked
environment, and runs the suites from it."""

from pathlib import Path

from bench_host import LayerMock
from helpers import a_job, hold, write_lg_env


def test_each_suite_imports_wisebench_from_the_trees_own_venv_with_its_mise_toml_applied(
    layer_project, monkeypatch, tmp_path
):
    """README "What a layer provides" and ADR 0007: the suites run with the interpreter of the
    tree's own `.venv`, made by `uv sync --locked`, under `mise exec`, which applies the tree's
    `mise.toml`.

    The tree is a layer mock whose lock pins this checkout's `wisebench`; it syncs offline from the
    session's uv cache. Each suite logs where it imported the plugin from and what it saw of the
    `mise.toml`.
    """
    monkeypatch.setenv("UV_CACHE_DIR", str(layer_project.cache))
    monkeypatch.setenv("UV_OFFLINE", "1")
    layer = LayerMock(tmp_path / "layer", layer_project)
    tree = layer.origin

    a_job(tree, runs_environment_method=True).run(write_lg_env(tmp_path), [], holding=hold)

    suites = {each.step: each for each in layer.steps() if each.step.endswith("_suite")}
    assert sorted(suites) == ["host_suite", "target_suite"], f"both suites ran: {sorted(suites)}"
    for name, suite in suites.items():
        assert Path(suite.module).is_relative_to(tree / ".venv"), (
            f"{name} imported wisebench from {suite.module}, not from {tree}/.venv"
        )
        applied = suite.env.get("LAYER_MOCK_MISE")
        assert applied == "applied", f"{name} saw LAYER_MOCK_MISE={applied!r}, not the mise.toml's"
