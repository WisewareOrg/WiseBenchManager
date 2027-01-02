<!-- @component A run as a whole: how it ended, its commit, and when each of its parts waited and ran. A part is chosen
here. -->
<script lang="ts">
  import type { PartState, Run } from '#lib/boundary';
  import { clock, duration, moment, since } from '#lib/format';
  import { holderEnding, lanes, type Named, wholeRunName } from '#lib/names';
  import Commit from './Commit.svelte';
  import Icon from './Icon.svelte';
  import Key from './Key.svelte';
  import Mark from './Mark.svelte';
  import Panel from './Panel.svelte';
  import PartLink from './PartLink.svelte';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    run: Run;
    chosen: Named | undefined;
    now: number;
    /** The address of this page with a part chosen. */
    pageOf: (part: string) => string;
  }
  const { run, chosen, now, pageOf }: Props = $props();

  const isChosen = (of: Named): boolean => of.part.part === chosen?.part.part;
  const rows = $derived(lanes(run));
  const outcome = $derived(run.state.charAt(0).toUpperCase() + run.state.slice(1));
  /** A stretch of the time axis in which a part waited or ran. */
  interface Stretch {
    of: Named;
    state: PartState | 'waited';
    from: number;
    until: number;
  }
  /** When a part waited and ran, as far as it is known. */
  const stretches = ({ parts }: { parts: Named[] }): Stretch[] =>
    parts.flatMap((of) => {
      const { startedAt, state, durationMs } = of.part;
      const waits = of.part.waits ?? [];
      const waitedUntil = Math.max(...waits.map(({ until }) => until ?? now));
      const waited = waits.slice(0, 1).map(({ from }) => ({ of, state: 'waited' as const, from, until: waitedUntil }));
      const length = state === 'running' ? since(startedAt, now) : durationMs;
      return startedAt === null || length === null
        ? waited
        : [...waited, { of, state, from: startedAt, until: startedAt + length }];
    });
  const all = $derived(rows.flatMap((row) => stretches(row)));
  const end = $derived(
    Math.max(run.startedAt + 1, run.endedAt ?? (run.state === 'running' ? now : 0), ...all.map(({ until }) => until)),
  );
  const share = (ms: number): string => `${String((ms / (end - run.startedAt)) * 100)}%`;

  const MEANINGS = [
    { word: 'passed', colour: 'ok' },
    { word: 'failed', colour: 'fail' },
    { word: 'running', colour: 'live' },
    { word: 'stopped', colour: 'off' },
    { word: 'unknown', colour: 'unmade' },
    { word: 'waited', colour: 'off', dotted: true },
  ];
  const meanings = $derived(MEANINGS.filter(({ word }) => all.some(({ state }) => state === word)));

  const took = $derived.by(() => {
    if (run.state === 'running') return `running ${duration(since(run.startedAt, now))}`;
    return run.endedAt === null ? 'how long is not recorded' : `took ${duration(run.endedAt - run.startedAt)}`;
  });
  /** What the chosen part waited for, one thing after the other; empty when it did not wait. */
  const waited = $derived.by(() => {
    if (!chosen) return '';
    const { part, name } = chosen;
    if (!part.waits) return `What ${name} waited for is not recorded.`;
    const each = part.waits.map(
      ({ from, until, holder }) => duration((until ?? now) - from) + holderEnding(holder, run, part, 'for'),
    );
    return each.length > 0 ? `${name} waited ${each.join(', then ')}.` : '';
  });
</script>

<Panel title={outcome}>
  {#snippet heading()}
    {#if run.state === 'failed'}
      <StandsOut look="red" class="chip">{outcome}</StandsOut>
    {:else}
      <span class="outcome"><Mark state={run.state} />{outcome}</span>
    {/if}
  {/snippet}
  {#snippet figure()}
    <span>{moment(run.startedAt)}</span>
    <span>{took}</span>
    {#if run.jenkins !== null}
      <a class="button" href={run.jenkins} target="_blank" rel="noopener external">
        Open in Jenkins<Icon name="away" />
      </a>
    {/if}
  {/snippet}
  <div class="facts">
    <Commit commit={run.commit} />
    <span class="minor">{wholeRunName(run.job, run.run)}</span>
  </div>
  {#each rows as row (row.machine)}
    <div class="lane axis-of">
      <h3>{row.machine}</h3>
      <div>
        <ul aria-label={row.machine}>
          {#each row.parts as of (of.part.part)}
            <li><PartLink {run} {of} href={pageOf(of.part.part)} chosen={isChosen(of)} {now} /></li>
          {/each}
        </ul>
        <div class="axis" role="group" aria-label={`When each part ran on ${row.machine}`}>
          {#each stretches(row) as { of, state, from, until } (`${of.part.part} ${state}`)}
            <StandsOut
              look={state === 'failed' ? 'red' : null}
              class={['stretch', state, { chosen: isChosen(of) && state !== 'waited', inner: of.during }]}
              role="img"
              aria-label={`${of.name}, ${state}, ${duration(until - from)}`}
              title={`${of.name}, ${state}, ${duration(until - from)}`}
              data-name={of.name}
              style={`left: ${share(from - run.startedAt)}; width: ${share(until - from)}`}
            />
          {/each}
        </div>
      </div>
    </div>
  {/each}
  {#if all.length > 0}
    <div class="under-axis">
      <div class="ticks">
        <span>{clock(run.startedAt)}</span>
        {#each [0.25, 0.5, 0.75, 1] as at (at)}<span>{duration((end - run.startedAt) * at)}</span>{/each}
      </div>
      <Key {meanings} />
    </div>
  {/if}
  {#if waited}<p class="under-axis second">{waited}</p>{/if}
</Panel>
