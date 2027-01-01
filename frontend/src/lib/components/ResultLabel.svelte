<!-- @component The name of a test as words, with its parameters as a tag. -->
<script lang="ts">
  import type { Result } from '#lib/boundary';
  import { resultName } from '#lib/names';

  const { result }: { result: Result } = $props();
  const name = $derived(resultName(result.name));
</script>

<span class="result-name" title={result.test}>
  <span class="cut">{name.words}</span>
  {#if name.tag}<span class="tag">{name.tag}</span>{/if}
</span>
