<!-- @component The menu: what is live, the past of each project on each kind of machine, and signing out. -->
<script lang="ts">
  import { ask } from '#lib/ask';
  import { getProjects, type ProjectEntry } from '#lib/boundary';
  import { machineName } from '#lib/names';
  import { getLive } from '#lib/live.svelte';
  import MenuLink from './MenuLink.svelte';

  const live = getLive();
  let projects = $state<ProjectEntry[]>([]);
  const past = $derived(
    projects.flatMap(({ project, name, machines }) =>
      machines.map(({ machine }) => ({
        href: `/builds/${encodeURIComponent(project)}/${encodeURIComponent(machine)}`,
        label: `${name}, ${machineName(machine)}`,
      })),
    ),
  );

  // A run that was added to the past can be the first of its project. While they cannot be read, the last ones stay.
  $effect(() => {
    void live.history();
    void ask(getProjects()).then((all) => {
      projects = all ?? projects;
    });
  });
</script>

<nav class="menu" aria-label="Main">
  <b class="brand">Souschef</b>
  <MenuLink href="/" label="Live" />
  <h2>History</h2>
  {#each past as { href, label } (href)}
    <MenuLink {href} {label} />
  {/each}
  <form method="post" action="/auth/logout"><button>Sign out</button></form>
</nav>
