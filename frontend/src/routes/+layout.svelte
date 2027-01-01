<!-- @component The frame of every page: the menu, and what makes the page less than sure. -->
<script lang="ts">
  import '../app.css';
  import type { Snippet } from 'svelte';
  import Menu from '#lib/components/Menu.svelte';
  import Statements from '#lib/components/Statements.svelte';
  import { provideLive } from '#lib/live.svelte';

  const { children }: { children: Snippet } = $props();
  provideLive().listen();
</script>

<a class="skip" href="#main">Skip to the page</a>
<div class="app">
  <Menu />
  <main id="main">
    <Statements />
    {@render children()}
  </main>
</div>
