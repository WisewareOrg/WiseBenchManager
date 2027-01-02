<!-- @component The menu at the side: it shows what is below one section and hides the rest. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { page } from '$app/state';
  import { ask } from '#lib/ask';
  import { getProjects, type ProjectEntry } from '#lib/boundary';
  import { getFrame } from '#lib/frame.svelte';
  import { getLive } from '#lib/live.svelte';
  import { buildsPage, cachesPage, imagesPage, insightsPage, nowPage, testsPage } from '#lib/paths';
  import Icon from './Icon.svelte';
  import MenuLinks from './MenuLinks.svelte';
  import MenuSection from './MenuSection.svelte';

  const live = getLive();
  const frame = getFrame();
  const section = $derived(frame.place?.section ?? '');
  let sections: HTMLElement;

  // A run that was added to the past can be the first of its project. While they cannot be read, the last ones stay.
  const projects = live.ask(async (last: ProjectEntry[] | undefined) => (await ask(getProjects())) ?? last ?? []);
  $effect(() => {
    frame.known = projects.latest;
  });

  const address = (): string => page.url.pathname;
  // Whoever arrives at a page sees its section open, unless that would lie over the page.
  $effect(() => {
    void address();
    frame.open = frame.folded ? '' : section;
    frame.peek = false;
    frame.shown = false;
  });
</script>

<svelte:window
  onkeydown={({ key }: KeyboardEvent) => {
    if (key === 'Escape' && frame.folded) frame.open = '';
  }}
  onclick={(event: MouseEvent) => {
    if (frame.folded && !event.composedPath().includes(sections)) frame.open = '';
  }}
/>

<nav id="menu" class="menu" aria-label="Main">
  <div class="brand">
    <a href={resolve(nowPage())}>Souschef</a>
    <button
      aria-label={frame.folded ? 'Unfold the menu' : 'Fold the menu'}
      aria-expanded={!frame.folded}
      onclick={() => {
        frame.fold();
      }}
    >
      <Icon name="fold" />
    </button>
  </div>
  <div class="sections" bind:this={sections}>
    <div class={['section', { here: section === 'Live' }]}>
      <a class="top" href={resolve(nowPage())} aria-current={section === 'Live' ? 'page' : undefined}>
        <Icon name="live" /><span>Live</span>
      </a>
    </div>
    <MenuSection name="Insights" pageOf={insightsPage}><Icon name="insights" /></MenuSection>
    <MenuSection name="Builds" pageOf={buildsPage}><Icon name="builds" /></MenuSection>
    <MenuSection name="Tests" pageOf={testsPage}><Icon name="tests" /></MenuSection>
    <MenuSection name="Images" pageOf={imagesPage}><Icon name="images" /></MenuSection>
    <MenuSection name="Caches" pageOf={cachesPage}><Icon name="caches" /></MenuSection>
    {#if live.status}<MenuLinks links={live.status.links} />{/if}
  </div>
  <form method="post" action="/auth/logout">
    <button class="top"><Icon name="out" /><span>Sign out</span></button>
  </form>
</nav>
