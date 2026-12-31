<script lang="ts">
	import { countOutcomes, type PytestRun } from '$lib/parse/pytest';
	import { duration } from '$lib/format';
	import Meter from './Meter.svelte';
	import State from './State.svelte';

	let { run, now }: { run: PytestRun; now: number } = $props();
	const counts = $derived(countOutcomes(run));
	const done = $derived(run.tests.filter((t) => t.outcome !== 'running').length + run.files.reduce((n, f) => n + f.results.length, 0));
	const stateOf = (o: string) => (o === 'error' ? 'failed' : o === 'xfailed' ? 'skipped' : o === 'xpassed' ? 'unstable' : o);
</script>

<div class="stack">
	<div class="row">
		<strong>pytest</strong>
		<span class="chip passed">{counts.passed} passed</span>
		{#if counts.failed + counts.error}<span class="chip failed">{counts.failed + counts.error} failed</span>{/if}
		{#if counts.skipped}<span class="chip skipped">{counts.skipped} skipped</span>{/if}
		{#if run.summary}<span class="muted small">finished in {run.summary.duration}</span>{:else}<span class="chip running">running</span>{/if}
	</div>
	{#if run.selected}<Meter {done} total={run.selected} label="Tests" tone={counts.failed + counts.error ? 'err' : 'ok'} />{/if}
	{#if run.deselected}<p class="faint small" style="margin: 0">{run.deselected} deselected of {run.collected} collected.</p>{/if}

	{#if run.tests.length}
		<div class="table-wrap">
			<table>
				<tbody>
					{#each run.tests as t (t.id + (t.t0 ?? ''))}
						<tr>
							<td style="width: 1%"><State state={stateOf(t.outcome)} label={t.outcome} /></td>
							<td class="mono small" style="word-break: break-all">
								{#if t.output.length || t.failure.length || t.message}
									<details open={t.outcome === 'running' || t.outcome === 'failed' || t.outcome === 'error'}>
										<summary>{t.id}{#if t.message}<span class="muted"> — {t.message}</span>{/if}</summary>
										{#if t.output.length}<pre class="log">{t.output.join('\n')}</pre>{/if}
										{#if t.failure.length}<pre class="log">{t.failure.join('\n')}</pre>{/if}
									</details>
								{:else}{t.id}{/if}
							</td>
							<td class="right nowrap small muted" style="width: 1%">
								{#if t.t0 && t.t1}{duration(t.t1 - t.t0)}{:else if t.t0 && t.outcome === 'running'}{duration(now - t.t0)}{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
	{:else if run.files.length}
		<div class="table-wrap">
			<table>
				<tbody>
					{#each run.files as f (f.file)}
						<tr>
							<td class="mono small">{f.file}</td>
							<td>
								<span class="dots" role="img" aria-label="{f.results.length} tests">
									{#each f.results as r, i (i)}<span class="dot {r}" title={r}></span>{/each}
								</span>
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</div>
		{#each run.unnamed as f (f.name)}
			<details open>
				<summary class="mono small"><span class="chip failed">failed</span> {f.name}{#if f.message}<span class="muted"> — {f.message}</span>{/if}</summary>
				<pre class="log">{f.lines.join('\n')}</pre>
			</details>
		{/each}
		<p class="faint small" style="margin: 0">
			This run's output names no tests (pytest without <code>-v</code>); names and output appear once Jenkins publishes the test report, or in runs started with <code>-v --capture=tee-sys</code>.
		</p>
	{:else if !run.summary}
		<p class="muted small" style="margin: 0">Collecting tests…</p>
	{/if}
</div>
