<!-- @component A section of the menu with the kinds of machine below it, by project where there are several. One that would
open to a single page is a link to that page. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import { resolve } from '$app/paths';
  import type { ProjectEntry } from '#lib/boundary';
  import { getFrame, type Kind, type Section } from '#lib/frame.svelte';
  import Icon from './Icon.svelte';
  import MenuFold from './MenuFold.svelte';
  import MenuKind from './MenuKind.svelte';
  import MenuKinds from './MenuKinds.svelte';

  interface Props {
    name: Section;
    /** The address of the section's page for a kind of machine. */
    pageOf: (project: string, machine: string) => string;
    /** Whether it has one page for a whole project, which is that of its first kind of machine. */
    whole?: boolean;
    /** Its sign. */
    children: Snippet;
  }
  const { name, pageOf, whole = false, children }: Props = $props();
  const frame = getFrame();

  const kindsOf = ({ project, machines }: ProjectEntry): Kind[] =>
    machines.slice(0, whole ? 1 : undefined).map(({ machine }) => ({ project, machine }));
  const kinds = $derived(frame.projects.flatMap((project) => kindsOf(project)));
  const here = $derived(frame.place?.section === name);

  /** The project whose kinds of machine are shown: that of the page at first. */
  const own = $derived(frame.place?.kind?.project ?? '');
  let project = $derived(own);
</script>

{#if kinds.length === 1}
  <div class={['section', { here }]} role="group" aria-label={name}>
    {#each kinds as { project: of, machine } (machine)}
      <a class="top" href={resolve(pageOf(of, machine))} aria-current={here ? 'page' : undefined}>
        {@render children()}<span>{name}</span>
      </a>
    {/each}
  </div>
{:else}
  <MenuFold {name} {here} sign={children}>
    {#if frame.projects.length > 1}
      {#each frame.projects as entry (entry.project)}
        {#if kindsOf(entry).length === 1}
          {#each kindsOf(entry) as kind (kind.machine)}
            <MenuKind section={name} {kind} label={entry.name} {pageOf} {whole} />
          {/each}
        {:else}
          <button
            class="item"
            aria-expanded={project === entry.project}
            onclick={() => (project = project === entry.project ? '' : entry.project)}
          >
            <span class="cut">{entry.name}</span><Icon name="open" />
          </button>
          {#if project === entry.project}
            <div class="deeper"><MenuKinds section={name} kinds={kindsOf(entry)} {pageOf} /></div>
          {/if}
        {/if}
      {/each}
    {:else}
      <MenuKinds section={name} {kinds} {pageOf} />
    {/if}
  </MenuFold>
{/if}
