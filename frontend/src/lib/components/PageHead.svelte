<!-- @component The title of a page, which also tells the menu where one is. On a phone the menu is behind its button. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { getFrame, type Place } from '#lib/frame.svelte';
  import { machineName, runName, shortRunName, wholeRunName } from '#lib/names';
  import { buildsPage, nowPage, testsPage } from '#lib/paths';
  import Icon from './Icon.svelte';

  const { section, kind = null, run = null }: Pick<Place, 'section'> & Partial<Place> = $props();
  const frame = getFrame();
  let button: HTMLElement;

  $effect.pre(() => {
    frame.place = { section, kind, run };
  });

  /** The page that a run was opened from; null until its kind of machine is known. */
  const back = $derived.by(() => {
    if (section === 'Live') return nowPage();
    return kind && (section === 'Tests' ? testsPage : buildsPage)(kind.project, kind.machine);
  });
  /** The kind of machine, where the page is of one, and its project where that is not the only one. */
  const of = $derived.by(() => {
    if (!kind) return '';
    const project = frame.projects.length > 1 && frame.projects.find((entry) => entry.project === kind.project);
    return [...(section === 'Caches' ? [] : [machineName(kind.machine)]), ...(project ? [project.name] : [])].join(
      ', ',
    );
  });
  const title = $derived(run ? runName(run.job, run.run) : `${section} ${of}`.trim());
</script>

<svelte:head><title>{`${title} · Souschef`}</title></svelte:head>
<svelte:window
  onkeydown={({ key }: KeyboardEvent) => {
    if (key !== 'Escape' || !frame.shown) return;
    frame.shown = false;
    button.focus();
  }}
/>

<header class="title">
  <button
    bind:this={button}
    aria-label="Menu"
    aria-expanded={frame.shown}
    aria-controls="menu"
    onclick={() => (frame.shown = !frame.shown)}
  >
    <Icon name={frame.shown ? 'shut' : 'menu'} />
  </button>
  {#if run}
    <h1>
      {#if back}<a class="of" href={resolve(back)}>{section}</a>{:else}<span class="of">{section}</span>{/if}
      <span class="minor">/</span>
      <span title={wholeRunName(run.job, run.run)}>{shortRunName(run.job, run.run)}</span>
    </h1>
  {:else}
    <h1>{section} <span class="of">{of}</span></h1>
  {/if}
</header>
