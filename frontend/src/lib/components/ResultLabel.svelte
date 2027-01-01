<!-- @component The name of a test as words, with its parameters as a tag, unless that is already shown beside it. -->
<script lang="ts">
  import type { Result } from '#lib/boundary';
  import { resultName } from '#lib/names';

  interface Props {
    result: Pick<Result, 'test' | 'name'>;
    /** The requirements that stand beside it. */
    beside?: Array<string | null>;
  }
  const { result, beside = [] }: Props = $props();
  const name = $derived(resultName(result.name));
</script>

<span class="result-name" title={result.test}>
  <span class="cut">{name.words}</span>
  {#if name.tag && !beside.includes(name.tag)}<span class="tag">{name.tag}</span>{/if}
</span>
