<!--
  @component The bench: what is queued, what each machine is doing, the timeline of runs and where each target stands.
-->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { buildHref, runHref, testHref } from '#lib/format';
  import { getLive } from '#lib/live.svelte';
  import { clock, dur, n, pct, plural } from '#lib/words';
  import Bar from '#lib/components/Bar.svelte';
  import Lead from '#lib/components/Lead.svelte';
  import { benchLead, newestBuilds, newestTests } from '#lib/lead';
  import Mark from '#lib/components/Mark.svelte';
  import type { BuildItem, TestRunItem } from '#lib/boundary';

  const live = getLive();
  const core = $derived(live.core!);
  type Item = (BuildItem | TestRunItem) & { kind: 'build' | 'test' };
  const items = $derived<Item[]>([
    ...core.builds.map((b) => ({ ...b, kind: 'build' as const })),
    ...core.tests.map((t) => ({ ...t, kind: 'test' as const })),
  ]);
  const href = (i: Item) =>
    i.kind === 'build'
      ? buildHref(i.job, i.number, (i as BuildItem).page)
      : testHref(i.job, i.number, i.board, (i as TestRunItem).dir);
  /** Machines that built come first; the role line says what each has run, or its Jenkins labels if none. */
  const machines = $derived(
    [...core.agents].sort(
      (a, b) =>
        Number(core.builds.some((x) => x.agent === b.name)) - Number(core.builds.some((x) => x.agent === a.name)) ||
        a.name.localeCompare(b.name),
    ),
  );
  /** What a machine does, in the words the newest run that used it gave its steps, else its Jenkins labels. */
  const roleOf = (a: { name: string; labels: string[] }) => {
    const mine = items.filter((i) => i.agent === a.name);
    const newest = mine.reduce<Item | undefined>(
      (best, i) => (!best || (i.startedAt ?? 0) > (best.startedAt ?? 0) ? i : best),
      undefined,
    );
    const labels = mine.filter((i) => i.job === newest?.job && i.number === newest.number).map((i) => i.label);
    return [...new Set(labels)].join(', ') || a.labels.join(', ');
  };
  const lanes = $derived(
    [...new Set([...core.builds.map((b) => b.board), ...core.tests.map((t) => t.board)])]
      .filter((l): l is string => l !== null)
      .sort(),
  );
  const nBuilds = $derived(core.builds.filter((b) => b.state === 'running').length);
  const nTests = $derived(core.tests.filter((t) => t.state === 'running').length);
  const inProgress = $derived(
    [nBuilds > 0 && plural(nBuilds, 'build'), nTests > 0 && plural(nTests, 'test run')].filter(Boolean),
  );
  const lead = $derived(benchLead(core));
  /** What tells one build or test run from another on the timeline. */
  const keyOf = (x: BuildItem | TestRunItem): string =>
    `${x.job}#${String(x.number)}:${x.board ?? ''}:${'dir' in x ? x.dir : 'build'}`;
  /** Blocks of a failure that is still the newest word on its target: the timeline fills these red. */
  const nowBad = $derived(
    new Set([...newestBuilds(core), ...newestTests(core)].filter((x) => x.state === 'failed').map((x) => keyOf(x))),
  );
  const heading = $derived(nBuilds + nTests === 0 ? 'Nothing is running' : `${inProgress.join(' and ')} in progress`);
  const nextFor = (labels: string[]) => core.coming.find((c) => c.runsOn !== null && labels.includes(c.runsOn));

  // Timeline: one lane per machine; a block starts at the first step, the wait before it is the dotted line above.
  const stamp = (i: Item) => i.startedAt;
  const span = $derived.by(() => {
    const starts = items.map((i) => (stamp(i) ?? live.now) - i.waitedMs);
    const start = Math.max(Math.min(live.now, ...starts) - 60000, live.now - 24 * 3600 * 1000);
    return { start, len: Math.max(1, live.now - start) };
  });
  const x = (t: number) => ((t - span.start) / span.len) * 100;
  const ticks = $derived.by(() => {
    const every = 9e5 * Math.max(1, Math.ceil(90 / ((9e5 / span.len) * 1000)));
    const out: number[] = [];
    for (let t = Math.ceil(span.start / every) * every; t < live.now - every / 2; t += every) out.push(t);
    return out;
  });
  const lane = (name: string) =>
    items.filter((i) => i.agent === name && i.startedAt !== null).sort((a, b) => a.startedAt! - b.startedAt!);
  const endOf = (i: Item) => (i.state === 'running' ? live.now : (i.endedAt ?? i.startedAt! + (i.durationMs ?? 0)));
  const title = (i: Item) => {
    const what = `${i.job} #${String(i.number)}, ${i.label.toLowerCase()}, ${i.board ?? ''}`;
    const waited = i.waitedMs ? `, after waiting ${dur(i.waitedMs)}` : '';
    return `${what}: ${i.state}, ${dur(endOf(i) - i.startedAt!)}${waited}`;
  };
  const blockKey = (i: Item) => `${i.kind}${i.job}${String(i.number)}${i.board ?? ''}${'dir' in i ? i.dir : i.page}`;
  const label = (i: Item) => i.label;

  const lastOn = (agent: string) =>
    items
      .filter((i) => i.agent === agent && i.state !== 'running' && i.endedAt)
      .sort((a, b) => b.endedAt! - a.endedAt!)[0];
  /** A state that says how a step went: a step that is running, stopped or never ran says nothing about its target. */
  const finished = (state: string): boolean => state === 'passed' || state === 'failed' || state === 'unstable';
  /**
   * Where a target stands: how the last step its newest run declares (or, for a run that declared nothing, the last
   * that ran) last finished. Until that step has finished in the newest run, the run before it that did.
   */
  const standing = (lane: string) => {
    const mine = [...core.builds.filter((b) => b.board === lane), ...core.tests.filter((t) => t.board === lane)].sort(
      (a, b) => (b.startedAt ?? Infinity) - (a.startedAt ?? Infinity),
    );
    const newest = mine.at(0);
    if (!newest) return undefined;
    const here = (x: { job: string; number: number }) => x.job === newest.job && x.number === newest.number;
    const last = [...mine.filter((x) => here(x)), ...core.coming.filter((c) => c.board === lane && here(c))].reduce(
      (a, b) => (b.order > a.order ? b : a),
    );
    // The same step in an earlier run: by the name the plan gave it, or by the agent label it needs, since an older
    // run may have named it differently.
    const sameStep = (t: (typeof core.tests)[number]) =>
      t.label === last.label ||
      (last.runsOn !== null && (core.agents.find((x) => x.name === t.agent)?.labels.includes(last.runsOn) ?? false));
    return (
      core.tests.find((t) => t.board === lane && finished(t.state) && sameStep(t)) ??
      (core.builds.some((b) => b === last) ? core.tests.find((t) => t.board === lane && finished(t.state)) : undefined)
    );
  };
</script>

<svelte:head><title>Bench · Souschef</title></svelte:head>

<h1 class="sr-only">Bench</h1>
<Lead {lead} />

<div>
  <div class="spread" style="margin-bottom: 12px">
    <h2 class="head">{heading}</h2>
    {#if !core.queue.length}<span class="small dim">Nothing is waiting in the queue.</span>{/if}
  </div>
  {#if core.queue.length}
    <div class="rows">
      {#each core.queue as q (q.id)}
        <div class="static" style="grid-template-columns: 16px 120px minmax(0, 1fr) auto">
          <Mark state={q.stuck ? 'unstable' : 'notreached'} /><b>{q.job}</b>
          <span class="dim">
            {q.why}{#if q.stuck}
              <span class="t-warn">Jenkins says it is stuck.</span>{/if}
          </span>
          <span class="dim nums">{dur(live.now - (q.since ?? live.now))}</span>
        </div>
      {/each}
    </div>
  {/if}
</div>

<div class="machines">
  {#each machines as a (a.name)}
    {const cur = $derived(items.find((i) => i.agent === a.name && i.state === 'running'))}
    {const upcoming = $derived(!cur && a.state !== 'offline' ? nextFor(a.labels) : undefined)}
    {#if a.state === 'offline'}
      <div class="panel machine offline" data-key={a.name}>
        <div class="spread">
          <h2 class="head">{a.name}</h2>
          <span class="small t-failed"><Mark state="failed" /> Offline</span>
        </div>
        <p class="small faint">{roleOf(a)}</p>
        <div class="what"><p class="dim">{a.offlineReason ?? 'Jenkins gives no reason.'}</p></div>
      </div>
    {:else if !cur}
      {const last = $derived(lastOn(a.name))}
      <div class="panel machine idle" data-key={a.name}>
        <div class="spread">
          <h2 class="head">{a.name}</h2>
          <span class="small faint">Idle</span>
        </div>
        <p class="small faint">{roleOf(a)}</p>
        <div class="what">
          <p class="dim">
            {#if last}Last ran <a class="link" href={href(last)}>{last.job} #{last.number}</a>, ended {clock(
                last.endedAt!,
              )}{:else}Nothing has run here yet.{/if}
          </p>
          {#if upcoming}<p class="dim">
              {upcoming.label} of
              <a class="link" href={resolve(runHref(upcoming.job, upcoming.number))}>
                {upcoming.job} #{upcoming.number}
              </a>
              comes here, {upcoming.holder.text}.
            </p>{/if}
        </div>
      </div>
    {:else}
      {const t = $derived(cur.kind === 'test' ? (cur as TestRunItem) : null)}
      {const b = $derived(cur.kind === 'build' ? (cur as BuildItem) : null)}
      <a class="panel machine running" data-key={a.name} href={href(cur)}>
        <div class="spread">
          <h2 class="head">{a.name}</h2>
          <span class="small t-running"><Mark state="running" /> {cur.job} #{cur.number}</span>
        </div>
        <p class="small faint">{roleOf(a)}</p>
        <div class="what">
          {#if b?.tasks}
            <p class="display">{Math.floor(pct(b.tasks.done, b.tasks.total))}%</p>
            <p class="dim cut">{n(b.tasks.done)} of {n(b.tasks.total)} tasks, {b.tasks.running} running now</p>
          {:else if t?.counts.total}
            <p class="display">
              {t.counts.done} <span class="faint">of {t.counts.total}</span>{#if t.counts.failed}
                <span class="head t-failed">{t.counts.failed} failed</span>{/if}
            </p>
            <p class="dim cut">
              {#if t.current}{t.current.name}
                {#if t.current.tag}<span class="tag">{t.current.tag}</span>{/if}
                {t.current.startedAt ? dur(live.now - t.current.startedAt) : ''}{:else}Between tests{/if}
            </p>
          {:else if t && t.stepId !== null}
            <p class="display">{t.counts.done} <span class="faint">tests done</span></p>
            <p class="dim cut">{t.current ? t.current.name : 'Between tests'}</p>
          {:else}
            <p class="display">{cur.label}</p>
            <p class="dim cut">{cur.verdict}</p>
          {/if}
          {#if cur.progress !== null}<Bar p={cur.progress} />{/if}
        </div>
      </a>
    {/if}
  {/each}
</div>

<section class="panel">
  <div class="spread" style="margin-bottom: 16px">
    <h2 class="head">Timeline</h2>
    <span class="key">
      <span><i style="height: 10px; background: var(--ok)"></i>passed</span>
      <span><i style="height: 10px; background: var(--fail)"></i>failed</span>
      <span><i style="height: 10px; background: var(--live)"></i>running</span>
      <span>
        <i
          style="height: 3px; vertical-align: 3px; width: 16px;
            background: repeating-linear-gradient(90deg, var(--live) 0 4px, transparent 4px 8px)"
        ></i>waiting for the machine
      </span>
    </span>
  </div>
  <div class="lanes">
    {#each machines as a (a.name)}
      <div class="lane-name">{a.name}</div>
      <div class="lane">
        {#each lane(a.name) as i (blockKey(i))}
          {const w = $derived(pct(endOf(i) - i.startedAt!, span.len))}
          {#if i.waitedMs}<i
              class="waited"
              title="{i.job} #{i.number} waited {dur(i.waitedMs)} for {a.name}"
              style="left: {x(i.startedAt! - i.waitedMs)}%; width: {pct(i.waitedMs, span.len)}%"
            ></i>{/if}
          <a
            class={['block', i.state, nowBad.has(keyOf(i)) && 'now-bad']}
            href={href(i)}
            title={title(i)}
            style="left: {x(i.startedAt!)}%; width: {w}%"
          >
            {#if w > 4}<span>#{i.number}</span>{/if}{#if w > 9}<span class="dim">
                {label(i)}, {dur(endOf(i) - i.startedAt!)}
              </span>{/if}
          </a>
        {/each}
      </div>
    {/each}
    <div class="axis">
      {#each ticks as t (t)}<span style="left: {x(t)}%">{clock(t)}</span>{/each}
      <span class="end" style="left: 100%">{clock(live.now)}</span>
    </div>
  </div>
</section>

<section>
  <h2 class="head" style="margin-bottom: 16px">Where each target stands</h2>
  <div class="machines" style="grid-template-columns: repeat(2, minmax(0, 1fr))">
    {#each lanes as board (board)}
      {const t = $derived(standing(board))}
      {#if !t}
        <div class="panel">
          <p class="small faint">{board}</p>
          <p class="title">No finished run yet</p>
          <p class="dim" style="margin-top: 8px">
            {core.tests.some((x) => x.board === board)
              ? 'The first one is running.'
              : 'Jenkins holds no run for this board.'}
          </p>
        </div>
      {:else}
        <div class="panel">
          <div class="spread">
            <p class="small faint">{board}</p>
            <a class="small link" href={resolve(testHref(t.job, t.number, t.board, t.dir))}>{t.job} #{t.number}</a>
          </div>
          <p class="title"><Mark state={t.state} /> {t.verdict}</p>
          <div style="margin-top: 12px">
            {#each t.failing as f (f.id)}
              <a
                class="test"
                style="grid-template-columns: minmax(0, 1fr) auto; width: auto; margin: 0 -8px"
                href={resolve(testHref(t.job, t.number, t.board, t.dir, f.id))}
              >
                <span class="cut">{f.name}</span>{#if f.tag}<span class="tag">{f.tag}</span>{/if}
              </a>
            {/each}
          </div>
        </div>
      {/if}
    {/each}
  </div>
</section>
