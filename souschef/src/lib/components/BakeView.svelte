<!--
  @component One BitBake call, read from the console: how far it is, what runs now, what came from the cache, what went
  wrong.
-->
<script lang="ts">
  import { clock, cap, dur, n, pct, plural, stepName } from '$lib/words';
  import type { StepView } from '$lib/types';
  import Bar from './Bar.svelte';
  import Mark from './Mark.svelte';

  const { step, now, issues = true }: { step: StepView; now: number; issues?: boolean } = $props();
  const p = $derived(step.bitbake!);
  const live = $derived(step.state === 'running');
  const s = $derived(p.sstate);
  const found = $derived(s ? s.local + s.mirrors : 0);
  const running = $derived([...p.running].sort((a, b) => (a.since ?? 0) - (b.since ?? 0)));
  const longest = $derived.by(() => {
    const since = running.at(0)?.since;
    return since ? now - since : 1;
  });
  const ran = $derived(p.summary ? p.summary.attempted - p.summary.notRerun : null);
  const share = $derived(p.tasks ? pct(p.tasks.done, p.tasks.total) : 0);
</script>

<section class="panel">
  <div class="spread" style="margin-bottom: 20px">
    <p class="display">
      {#if live}
        {#if p.tasks}{n(p.tasks.done)} <span class="faint">of {n(p.tasks.total)} tasks</span>
        {:else if p.setscene}{n(p.setscene.done)} <span class="faint">of {n(p.setscene.total)} restored</span>
        {:else}{cap(p.phase)}{/if}
      {:else}{n(ran ?? 0)} <span class="faint">of {n(p.summary?.attempted ?? 0)} tasks had to run</span>{/if}
    </p>
    <span class="small dim nums">{stepName(step.command)}, {dur((step.endedAt ?? now) - (step.startedAt ?? now))}</span>
  </div>
  {#if live}<Bar p={share} big label="Tasks done" />{/if}
  <div class="phases">
    <span>
      <Mark state={p.parse || !live ? 'passed' : 'running'} />
      {p.parse
        ? p.parse.parsed
          ? `${n(p.parse.parsed)} recipe files parsed`
          : 'Recipes read from cache'
        : 'Reading recipes'}
    </span>
    {#if p.setscene}<span>
        <Mark state={p.tasks || !live ? 'passed' : 'running'} />
        {n(p.setscene.done)} tasks restored from cache
      </span>{/if}
    {#if live && p.tasks}<span><Mark state="running" /> {n(p.tasks.total - p.tasks.done)} tasks left</span>{/if}
  </div>
</section>

<div class="bake">
  <div class="stack">
    {#if live}
      <section class="panel jobs">
        <div class="spread" style="margin-bottom: 12px">
          <h2 class="head">Running now</h2>
          <span class="small dim">{plural(running.length, 'task')}, longest first</span>
        </div>
        {#each running as r (r.recipe + r.task)}
          <div class="job" title="{r.recipe}:{r.task}">
            <b class="cut" style="font-weight: 600">{r.recipe}</b><span class="small dim cut">
              {r.task.replace(/^do_/, '').replace(/_/g, ' ')}
            </span>
            <span><i class="run" style="display: block; width: {r.since ? pct(now - r.since, longest) : 0}%"></i></span>
            <span class="nums small">{r.since ? dur(now - r.since) : ''}</span>
          </div>
        {:else}<p class="empty">BitBake is between tasks.</p>{/each}
      </section>
    {:else if p.failedTasks.length}
      <section class="panel fail-sheet">
        <h2 class="head">Failed tasks</h2>
        <pre class="log">{p.failedTasks.join('\n')}</pre>
      </section>
    {:else}
      <section class="panel">
        <p class="empty">
          Finished{step.endedAt ? ` ${clock(step.endedAt)}` : ''}. {p.summary
            ? `${n(p.summary.notRerun)} tasks were already up to date.`
            : ''}
        </p>
      </section>
    {/if}
  </div>
  <div class="stack">
    {#if s}
      <section class="panel">
        <h2 class="head">From the cache</h2>
        <p class="title" style="margin: 8px 0 12px">{pct(found, s.wanted).toFixed(1)}%</p>
        <div class="split"><i style="flex: {found}"></i><i class="miss" style="flex: {s.missed}"></i></div>
        <dl class="small" style="margin-top: 12px">
          <div class="spread">
            <dt><i class="dot"></i>Found</dt>
            <dd>{n(found)}</dd>
          </div>
          <div class="spread">
            <dt><i class="dot miss"></i>Missing, so built</dt>
            <dd>{n(s.missed)}</dd>
          </div>
          <div class="spread">
            <dt>Of the found, from bakery</dt>
            <dd>{n(s.mirrors)}</dd>
          </div>
        </dl>
      </section>
    {/if}
    {#if issues}<section class="panel">
        <h2 class="head">
          {#if p.errorCount}<span class="t-failed">{plural(p.errorCount, 'error')}</span>,
          {/if}{plural(p.warningCount, 'warning')}
        </h2>
        <ul class="small dim" style="margin-top: 12px">
          {#each [...p.errors, ...p.warnings] as w (w)}<li style="margin-top: 8px">
              {w.replace(/^(WARNING|ERROR): /, '')}
            </li>{/each}
        </ul>
        {#if p.warningCount + p.errorCount > p.warnings.length + p.errors.length}<p
            class="small faint"
            style="margin-top: 8px"
          >
            The first few are shown; the raw log has the rest.
          </p>{/if}
      </section>{/if}
  </div>
</div>
