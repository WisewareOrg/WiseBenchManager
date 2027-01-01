<!-- @component The frame of every page: the menu, and what makes the page less than sure. -->
<script lang="ts">
  import '../app.css';
  import type { Snippet } from 'svelte';
  import Menu from '#lib/components/Menu.svelte';
  import Statements from '#lib/components/Statements.svelte';
  import { provideFrame } from '#lib/frame.svelte';
  import { provideLive } from '#lib/live.svelte';

  const { children }: { children: Snippet } = $props();
  provideLive().listen();
  const frame = provideFrame();
</script>

<a class="skip" href="#main">Skip to the page</a>
<div class={['app', { folded: frame.folded, shown: frame.shown }]}>
  <Menu />
  <main id="main">
    <Statements />
    {@render children()}
  </main>
</div>
