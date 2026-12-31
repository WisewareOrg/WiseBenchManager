<!-- @component The past builds of a project for one kind of machine, the newest first and as many as were asked for. -->
<script lang="ts">
  import { ask } from '#lib/ask';
  import { getBuilds, type BuildRows } from '#lib/boundary';
  import { moment } from '#lib/format';
  import { getLive } from '#lib/live.svelte';
  import Mark from './Mark.svelte';

  const { project, machine }: { project: string; machine: string } = $props();
  const live = getLive();

  /** How many pages of rows are shown. */
  let pages = $state(1);
  /** What was read last: nothing yet, or null when it could not be read. */
  let builds = $state<BuildRows | null>();

  /** The first pages of the list as one; null when one of them cannot be read. */
  async function read(count: number): Promise<BuildRows | null> {
    const all: BuildRows = { rows: [], next: '0' };
    for (let i = 0; i < count && all.next !== null; i++) {
      const page = await ask(getBuilds(project, machine, all.next));
      if (!page) return null;
      all.rows.push(...page.rows);
      all.next = page.next;
    }
    return all;
  }

  // The rows are read again whenever a run has been added to the past.
  $effect(() => {
    void live.history();
    let current = true;
    void read(pages).then((all) => {
      if (current) builds = all;
    });
    return () => {
      current = false;
    };
  });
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
