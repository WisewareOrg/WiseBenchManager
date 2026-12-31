<!-- @component The raw console text of a run, or of one step of it. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { page } from '$app/state';
  import type { load } from './+page.server';

  const { data }: { data: Awaited<ReturnType<typeof load>> } = $props();
</script>

<svelte:head><title>Log · Souschef</title></svelte:head>

<p class="small">
  <button
    class="link"
    onclick={() => {
      globalThis.history.back();
    }}
  >
    Back
  </button>
</p>
<h1 class="title">Raw log</h1>
<p class="dim">
  {data.scope}. {data.total.toLocaleString()} lines.{#if data.truncated}
    The last 4,000 are shown. <a class="link" href={resolve(`${page.url.pathname}?all=1${data.nodeQuery}`)}>
      Show everything
    </a>.{/if} A snapshot: reload for newer output.
</p>
<pre class="log">{data.text}</pre>
