<!-- @component The past builds of a project for one kind of machine, the newest first and as many as were asked for. -->
<script lang="ts">
  import { askPages } from '#lib/ask';
  import { getBuilds } from '#lib/boundary';
  import { moment } from '#lib/format';
  import { getLive } from '#lib/live.svelte';
  import Mark from './Mark.svelte';

  const { project, machine }: { project: string; machine: string } = $props();
  const live = getLive();

  /** How many pages of rows are shown. */
  let pages = $state(1);
  const answer = live.ask(() => askPages((before) => getBuilds(project, machine, before), pages));
  const builds = $derived(answer.latest);
</script>

{#if builds}
  <ul class="rows" aria-label="Builds">
    {#each builds.rows as row (`${row.job} ${row.run} ${String(row.part)}`)}
      <li>
        <Mark state={row.state} />
        <span class={['run', { failed: row.state === 'failed' }]}>{`${row.job} #${row.run}`}</span>
        <time class="when">{moment(row.startedAt)}</time>
      </li>
    {/each}
  </ul>
  {#if builds.next !== null}
    <button class="button" onclick={() => pages++}>More</button>
  {/if}
{:else if builds === null}
  <p>These builds cannot be read.</p>
{/if}
