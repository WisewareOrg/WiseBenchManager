<!--
  @component The frame of every page: the side navigation, the notices about the connection and Jenkins, and the
  announcements for screen readers.
-->
<script lang="ts">
  import '../app.css';
  import type { Snippet } from 'svelte';
  import Notices from '#lib/components/Notices.svelte';
  import Side from '#lib/components/Side.svelte';
  import { provideLive } from '#lib/live.svelte';
  import type { load } from './+layout.server';

  const { data, children }: { data: Awaited<ReturnType<typeof load>>; children: Snippet } = $props();
  // svelte-ignore state_referenced_locally
  const live = provideLive(data.snapshot);

  $effect(() => live.attach());
</script>

<a class="skip" href="#main">Skip to the page</a>
<div class={['app', { stale: live.old }]}>
  <Side />
  <main class="main" id="main">
    <Notices />
    {@render children()}
  </main>
</div>
<div class="sr-only" role="status" aria-live="polite">{live.announcement}</div>
