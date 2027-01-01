<!-- @component A run that goes on, and under it a panel for each of its parts that runs. While it cannot be read, its times
stand still. -->
<script lang="ts">
  import type { Run } from '#lib/boundary';
  import RunningParts from './RunningParts.svelte';
  import RunPanel from './RunPanel.svelte';

  interface Props {
    run: Run;
    /** Why it cannot be read at present; empty while it can. */
    unread: string;
    now: number;
  }
  const { run, unread, now }: Props = $props();

  /** The time that what is shown of the run is of. */
  let read = $state(0);
  $effect.pre(() => {
    if (read === 0 || !unread) read = now;
  });
</script>

<div class={['group', { still: unread }]}>
  <RunPanel {run} {unread} now={read} />
  <RunningParts {run} now={read} />
</div>
