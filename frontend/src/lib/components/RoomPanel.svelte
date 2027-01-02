<!-- @component The measured values with a limit other than zero, the least left first. A row opens to the value in every
run. -->
<script lang="ts">
  import type { Margin } from '#lib/boundary';
  import { pressed } from '#lib/builds';
  import { count } from '#lib/format';
  import { limitMeanings, marginKey } from '#lib/values';
  import Key from './Key.svelte';
  import LeftLine from './LeftLine.svelte';
  import Panel from './Panel.svelte';
  import RoomLeft from './RoomLeft.svelte';
  import ValueRow from './ValueRow.svelte';

  interface Props {
    project: string;
    machine: string;
    margins: Margin[];
    /** What is said when there is no such value. */
    none: string;
    deep: boolean;
    ondeep: () => void;
  }
  const { project, machine, margins, none, deep, ondeep }: Props = $props();

  /** How many values are shown at first. */
  const FIRST = 8;
  /** The row that is open; empty for none. */
  let open = $state('');

  const shown = $derived(deep ? margins : margins.slice(0, FIRST));
  const meanings = $derived(limitMeanings(shown.map(({ value }) => value)));
</script>

<Panel title="Room left to each limit" columns={7} {deep} ondeep={margins.length > FIRST ? ondeep : undefined}>
  {#if margins.length > 0}
    <div>
      <div class="row cells heads of-room">
        <span>Value and requirement</span><span class="wide">Up to its limit</span><span>Left</span>
        <span class="wide">Left, run by run</span>
      </div>
      <ul class="opening" aria-label="Measured values">
        {#each shown as margin (marginKey(margin))}
          <ValueRow
            {project}
            {machine}
            {margin}
            limits={margin.value.limits}
            columns="of-room"
            open={marginKey(margin) === open}
            onpress={() => (open = pressed(open, marginKey(margin)))}
          >
            <RoomLeft value={margin.value} />
            <LeftLine latest={margin.latest} />
          </ValueRow>
        {/each}
      </ul>
      {#if margins.length > shown.length}
        <p class="row minor">{`and ${count(margins.length - shown.length)} more`}</p>
      {/if}
      <Key {meanings} />
    </div>
  {:else}
    <p class="missing">{none}</p>
  {/if}
</Panel>
