<!--
  @component One test's output, fetched for this test only and then only its new lines. `tick` changes whenever the
  step has new output.
-->
<script lang="ts">
  import { collapse } from '$lib/words';

  const { endpoint, id, running, tick }: { endpoint: string; id: string; running: boolean; tick: number } = $props();
  const SHOWN = 400;
  /** A line break that survives Svelte's whitespace collapsing. */
  const BREAK = '\n';
  let lines = $state<string[]>([]);
  let total = $state(0);
  let loaded = $state(false);
  let follow = $state(true);
  let el = $state<HTMLPreElement>();
  let current = '';
  let busy = false;

  async function load(reset: boolean) {
    if (busy) return;
    busy = true;
    const asked = id;
    try {
      const res = await globalThis.fetch(
        `${endpoint}?id=${encodeURIComponent(id)}&after=${String(reset ? 0 : lines.length)}`,
      );
      if (res.ok && asked === id) {
        const body = (await res.json()) as { lines: string[]; total: number };
        lines = reset ? body.lines : [...lines, ...body.lines];
        total = body.total;
        loaded = true;
      }
    } catch {
      /* the next update asks again */
    } finally {
      busy = false;
    }
  }

  $effect(() => {
    if (id === current) return;
    current = id;
    lines = [];
    total = 0;
    loaded = false;
    follow = true;
    void load(true);
  });

  $effect(() => {
    // `tick` is read so that the effect runs again whenever the step has new output.
    if (running && loaded && tick >= 0) void load(false);
  });

  $effect(() => {
    if (follow && el && lines.length > 0) el.scrollTop = el.scrollHeight;
  });

  const shown = $derived(collapse(lines.slice(-SHOWN)));
  const onscroll = () => {
    if (el) follow = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
  };
</script>

{#if !loaded}
  <p class="empty">Loading the output…</p>
{:else if !lines.length}
  <p class="empty">{running ? 'This test has printed nothing yet.' : 'This test printed nothing.'}</p>
{:else}
  {#if total > SHOWN}<p class="small faint" style="margin-bottom: 8px">
      The last {SHOWN} of {total.toLocaleString()} lines.
    </p>{/if}
  <pre class="log follow" bind:this={el} {onscroll}>{#each shown as l, i (i)}{#if l.kind === 'strong'}<b>{l.text}</b
        >{:else if l.kind === 'error'}<span class="e">{l.text}</span>{:else}{l.text}{/if}{#if l.times > 1}<span
          class="times"> ({l.times} times)</span
        >{/if}{BREAK}{/each}</pre>
  {#if running && !follow}<button
      class="btn quiet to-end"
      onclick={() => ((follow = true), el && (el.scrollTop = el.scrollHeight))}
    >
      Go to the end
    </button>{/if}
{/if}
