# build-records

Distils what a Yocto build leaves on the builder into one small JSON file, so a web page can show the build without reading the builder. Python standard library only; nothing in it names a project.

```
build-records begin   --build-dir BUILD --machine M --out records/build-M.json
build-records collect --build-dir BUILD --machine M --out records/build-M.json [--job J --number N --commit SHA]
build-records collect ... --final --result passed|failed --image path/to/image
```

- `begin` once before the first BitBake call: it sets aside the event logs already there.
- `collect` after each BitBake call (buildhistory is shared and the next call overwrites it) and once more at the end with `--final` and `--result`, a failed build included. It is repeatable: a call already recorded is skipped.
- It always exits 0. A fault is noted in `collector.errors` of the record and on stderr, never as a failed build. `--strict` raises instead, for tests.
- BitBake's event payloads are pickles. They are read with every class replaced by an empty holder, so nothing a pickle names is imported or run. Of the environment BitBake logs, only ten settings are kept.

## The record (`schema` 1)

| Field | Meaning |
|---|---|
| `schema`, `machine`, `job`, `number`, `commit` | Identity. `job`, `number`, `commit` are what the pipeline passed. |
| `finished`, `result` | Set by `--final`. |
| `image` | `{name, size, sha256}` of `--image`, or null. |
| `calls[]` | One entry per BitBake call, in order. |
| `collector` | `{version, baseline, errors, updated}` |

A call: `id` (event log name), `targets`, `outcome` (`succeeded`, `failed`, `unfinished`), `settings` (the ten), `started_ms` (epoch), `duration_ms`, `sstate` (`wanted, local, mirrors, missed, current`; `local` is the builder's own store, `mirrors` is what came through SSTATE_MIRRORS), `task_columns` and `tasks` (rows `[recipe, version, task, start_ms, end_ms, outcome (0 ok, 1 failed), cpu_ms, rss_kib, written_bytes]`; times are offsets from `started_ms`; tasks restored from the cache are not rows but counted in `restored` per recipe), `chain` (`[recipe, task, start_ms, end_ms]`, the longest chain, first to last), `load` (`bucket_s`, `tasks` running at once, `processor` busy fraction per bucket), `issues` (`level, message, count, recipe, task`), `image` (`rootfs_kib`, `packages [name, recipe, version, size_kib]`, `needs [[package index, package index it needs]]`, `licences {recipe: licence}`) with `layers` (`{layer: branch:revision}`), and `history` (`taken`, `overwritten by a later call`, `this call made no image`). A call that found nothing to do has no tasks and no `load`: that is an answer.

Tests: `python3 -m unittest discover -s tests`. `tests/make_fixtures.py` writes the fixture build from a real one with names replaced.
