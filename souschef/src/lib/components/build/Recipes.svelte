<!--
  @component The recipes section of a build page: every recipe by the task time it added up to, with its tasks. `open`
  names the recipe to show unfolded.
-->
<script lang="ts">
  import { recipes } from '#lib/buildview';
  import type { BuildRecord } from '#lib/boundary';
  import { dur, n, size } from '#lib/words';

  const { record, open }: { record: BuildRecord; open: string | null } = $props();
  let kind = $state<'compiled' | 'not' | 'all'>('compiled');
  let find = $state('');
  const all = $derived(recipes(record));
  const shown = $derived(
    all
      .filter((r) => (kind === 'all' ? true : kind === 'compiled' ? r.compiled : !r.compiled))
      .filter(
        (r) => !find || r.recipe.includes(find.toLowerCase()) || r.layer.toLowerCase().includes(find.toLowerCase()),
      ),
  );
  const rows = $derived(
    open && !shown.some((r) => r.recipe === open) ? [...all.filter((r) => r.recipe === open), ...shown] : shown,
  );
  const most = $derived(Math.max(1, ...all.map((r) => r.taskMs)));
  const count = (k: typeof kind) =>
    all.filter((r) => (k === 'all' ? true : k === 'compiled' ? r.compiled : !r.compiled)).length;
  const LIMIT = 60;
</script>

<div class="spread">
  <div class="filter" role="group" aria-label="Which recipes">
    <button aria-current={kind === 'compiled' ? 'true' : undefined} onclick={() => (kind = 'compiled')}>
      Compiled {count('compiled')}
    </button>
    <button aria-current={kind === 'not' ? 'true' : undefined} onclick={() => (kind = 'not')}>
      Not compiled {count('not')}
    </button>
    <button aria-current={kind === 'all' ? 'true' : undefined} onclick={() => (kind = 'all')}>
      All {count('all')}
    </button>
  </div>
  <input
    class="find"
    type="search"
    placeholder="Find a recipe or layer"
    bind:value={find}
    aria-label="Find a recipe or layer"
  />
</div>
<section class="panel">
  <div class="bar-row small faint">
    <span>Recipe</span><span>Layer</span><span>Task time added up</span><span class="nums">Processor</span><span
      class="nums"
    >
      Ran
    </span><span class="nums">Restored</span>
  </div>
  {#each rows.slice(0, LIMIT) as r (r.recipe)}
    <details open={open === r.recipe} data-key={r.recipe}>
      <summary class="bar-row">
        <span><b style="font-weight: 600">{r.recipe}</b> <span class="small faint">{r.version}</span></span>
        <span class="small dim cut">{r.layer || '–'}</span>
        <span style="display: flex; gap: 8px; align-items: center">
          <span class="amount" style="width: {(r.taskMs / most) * 100}%"></span><span class="nums small">
            {dur(r.taskMs) || '0 s'}
          </span>
        </span>
        <span class="nums small">{r.cpuMs ? dur(r.cpuMs) : '–'}</span><span class="nums small">{r.ran}</span><span
          class="nums small"
        >
          {r.restored}
        </span>
      </summary>
      <table class="small" style="margin: 4px 0 12px 16px; width: calc(100% - 16px)">
        <thead>
          <tr class="faint">
            <th style="text-align: left">Task</th><th class="nums">Time</th><th class="nums">Processor</th><th
              class="nums"
            >
              Peak memory
            </th><th class="nums">Written</th>
          </tr>
        </thead>
        <tbody>
          {#each [...r.tasks].sort((a, b) => b.end - b.start - (a.end - a.start)) as t, i (i)}
            <tr>
              <td>{t.task.replace(/_/g, ' ')}</td><td class="nums">{dur(t.end - t.start) || '0 s'}</td><td class="nums">
                {t.cpuMs === null ? '–' : dur(t.cpuMs) || '0 s'}
              </td><td class="nums">{t.rssKib ? size(t.rssKib * 1024) : '–'}</td><td class="nums">
                {t.written ? size(t.written) : '–'}
              </td>
            </tr>
          {:else}<tr>
              <td colspan="5" class="dim">
                {r.restored}
                {r.restored === 1 ? 'task was' : 'tasks were'} restored from the cache; none ran.
              </td>
            </tr>{/each}
        </tbody>
      </table>
    </details>
  {:else}
    <p class="empty">{find ? `No recipe matches “${find}”.` : 'Nothing in this list.'}</p>
  {/each}
  {#if rows.length > LIMIT}<p class="small faint" style="margin-top: 12px">
      The {LIMIT} slowest of {n(rows.length)} are shown. Use the find box for the rest.
    </p>{/if}
</section>
