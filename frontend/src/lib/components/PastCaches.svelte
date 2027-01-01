<!-- @component What the past builds of a project for one kind of machine made again although the build caches could have
held it, and what each of them found there. -->
<script lang="ts">
  import { ask, askPages } from '#lib/ask';
  import { getBuilds, getRebuilt } from '#lib/boundary';
  import { getFrame } from '#lib/frame.svelte';
  import { getLive } from '#lib/live.svelte';
  import FoundPanel from './FoundPanel.svelte';
  import Loading from './Loading.svelte';
  import MadeAgainPanel from './MadeAgainPanel.svelte';
  import Panel from './Panel.svelte';

  const { project, machine }: { project: string; machine: string } = $props();
  const live = getLive();
  const frame = getFrame();

  const entry = $derived(frame.projects.find((one) => one.project === project));

  let pages = $state(1);
  const again = live.ask(() => ask(getRebuilt(project, machine)));
  const list = live.ask(() => askPages((before) => getBuilds(project, machine, before), pages));
  const made = $derived(again.latest);
  const builds = $derived(list.latest);
</script>

<div class="panels">
  {#if made === undefined}<Loading columns={5} />{:else}<MadeAgainPanel {made} />{/if}
  {#if builds === null}
    <Panel title="What each build found" columns={7}><p class="missing">These figures cannot be read.</p></Panel>
  {:else if builds && entry}
    <FoundPanel {entry} {machine} rows={builds.rows} onmore={builds.next === null ? undefined : () => pages++} />
  {:else}
    <Loading columns={7} />
  {/if}
</div>
