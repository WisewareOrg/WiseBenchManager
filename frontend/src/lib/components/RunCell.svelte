<!-- @component The run that a row of the past is of; it stands out when what the row shows failed. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import type { PartState } from '#lib/boundary';
  import RunName from './RunName.svelte';
  import StandsOut from './StandsOut.svelte';

  interface Props {
    job: string;
    run: string;
    /** How what the row shows ended. */
    state: PartState;
    /** Where the row leads, when it is a link. */
    page?: string | undefined;
  }
  const { job, run, state, page }: Props = $props();
</script>

<StandsOut look={state === 'failed' ? 'red' : null} class={['name', { chip: state === 'failed' }]}>
  {#if page === undefined}
    <RunName {job} {run} />
  {:else}
    <a class="name" href={resolve(page)}><RunName {job} {run} /></a>
  {/if}
</StandsOut>
