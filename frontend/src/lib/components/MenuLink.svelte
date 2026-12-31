<!-- @component A link of the menu, marked when it leads to the open page. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { page } from '$app/state';

  const { href, label }: { href: string; label: string } = $props();
</script>

<a href={resolve(href)} aria-current={page.url.pathname === href ? 'page' : undefined}>{label}</a>
