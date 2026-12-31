<!-- @component The frame of every page: the menu, and the statement that Souschef itself does not answer. -->
<script lang="ts">
  import '../app.css';
  import type { Snippet } from 'svelte';
  import Menu from '#lib/components/Menu.svelte';
  import { clock } from '#lib/format';
  import { provideLive } from '#lib/live.svelte';

  const { children }: { children: Snippet } = $props();
  const live = provideLive();
  live.listen();
</script>

<a class="skip" href="#main">Skip to the page</a>
<div class="app">
  <Menu />
  <main id="main">
    <div role="status">
      {#if live.lost}
        <p class="statement">
          {`Souschef has not answered since ${clock(live.heard)}. What is shown may be out of date.`}
        </p>
      {/if}
    </div>
    {@render children()}
  </main>
</div>
