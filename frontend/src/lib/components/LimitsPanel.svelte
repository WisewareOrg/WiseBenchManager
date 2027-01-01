<!-- @component What a test run measured, each value with what is left to its limits and the requirement behind each. -->
<script lang="ts">
  import type { Standing, TestRun } from '#lib/boundary';
  import { amount, bound, distance, left, thinnestFirst } from '#lib/values';
  import Key from './Key.svelte';
  import Panel from './Panel.svelte';
  import StandsOut from './StandsOut.svelte';

  const { tests }: { tests: TestRun } = $props();

  const LOOKS = { beyond: 'red', close: 'yellow', within: null } as const;
  const COLOURS: Record<Standing, string> = { beyond: 'fail', close: 'warn-fill', within: 'amount' };
  /** Where a bar has the limit, in per cent of its width; what is right of it is beyond. */
  const LIMIT_AT = 80;

  const values = $derived(thinnestFirst((tests.results ?? []).flatMap((result) => result.values)));
  const meanings = $derived(
    [
      { word: 'limit', colour: 'ink', shown: values.some(({ left: share }) => share !== null) },
      {
        word: 'less than 10 % left',
        colour: COLOURS.close,
        shown: values.some(({ standing }) => standing === 'close'),
      },
      { word: 'beyond the limit', colour: COLOURS.beyond, shown: values.some(({ standing }) => standing === 'beyond') },
    ].filter(({ shown }) => shown),
  );
  const used = (share: number): number => Math.min(100, Math.max(0, 1 - share) * LIMIT_AT);
</script>

<Panel title="Room left to each limit" columns={5}>
  {#if values.length > 0}
    <ul class="list" aria-label="Measured values">
      {#each values as value, i (i)}
        <li class="row value">
          <span class="name">{value.name}</span>
          <span class="figure-of">{amount(value.value, value.unit)}</span>
          {#if value.left !== null && value.standing}
            <span class="room">
              <i style:width={`${String(used(value.left))}%`} style:background={`var(--${COLOURS[value.standing]})`}
              ></i>
              <u style:left={`${String(LIMIT_AT)}%`}></u>
            </span>
            <StandsOut look={LOOKS[value.standing]} class={['share', { chip: value.standing !== 'within' }]}>
              {left(value.left)}
            </StandsOut>
          {:else if value.standing === 'beyond'}
            <StandsOut look="red" class="share chip">beyond</StandsOut>
          {/if}
          {#each value.limits as limit (limit.kind)}
            <span class="limit">
              <span>{bound(limit, value.unit)}</span>
              {#if limit.requirement}
                <span class="tag">{limit.requirement}</span>
              {:else}
                <span class="minor">requirement not recorded</span>
              {/if}
              <span class="amount">{distance(limit, value.unit)}</span>
            </span>
          {:else}
            <span class="limit minor">limit not recorded</span>
          {/each}
        </li>
      {/each}
    </ul>
    <Key {meanings} />
  {:else}
    <p class="missing">Not recorded</p>
  {/if}
</Panel>
