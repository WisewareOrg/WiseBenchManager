<!-- @component A page of the menu, with the run that is open below it. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { getFrame, type Kind, type Section } from '#lib/frame.svelte';
  import { shortRunName, wholeRunName } from '#lib/names';
  import { runPage } from '#lib/paths';

  interface Props {
    section: Section;
    kind: Kind;
    label: string;
    pageOf: (project: string, machine: string) => string;
    /** Whether the page is that of every kind of machine of the project. */
    whole?: boolean;
  }
  const { section, kind, label, pageOf, whole = false }: Props = $props();
  const frame = getFrame();

  const here = $derived(
    frame.place?.section === section &&
      frame.place.kind?.project === kind.project &&
      (whole || frame.place.kind.machine === kind.machine),
  );
  const run = $derived(here ? frame.place?.run : null);
</script>

<a class="item" href={resolve(pageOf(kind.project, kind.machine))} aria-current={here && !run ? 'page' : undefined}>
  <span class="cut">{label}</span>
</a>
{#if run}
  <a
    class="item run-item"
    href={resolve(runPage(run.job, run.run))}
    title={wholeRunName(run.job, run.run)}
    aria-current="page"
  >
    <span class="cut">{shortRunName(run.job, run.run)}</span>
  </a>
{/if}
