<!-- @component The commit that something was built from. -->
<script lang="ts">
  import { shortCommit } from '#lib/names';

  const { commit }: { commit: string | null } = $props();
</script>

<span title={commit}>commit <span class="mono">{shortCommit(commit)}</span></span>
