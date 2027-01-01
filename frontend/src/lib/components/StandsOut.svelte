<!-- @component What stands out. Nothing else on a page may use its two looks: red for what failed or is beyond a limit,
and yellow for what is close to a limit, fell silent or may be wrong. Without a look it is drawn like anything else. -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { HTMLAttributes } from 'svelte/elements';

  interface Props extends HTMLAttributes<HTMLElement> {
    look: 'red' | 'yellow' | null;
    /** The element it is: words in a line by default. */
    as?: 'span' | 'li' | 'p';
    children?: Snippet;
  }
  const { look, as = 'span', class: classes, children, ...rest }: Props = $props();
</script>

<svelte:element this={as} {...rest} class={[classes, look]}>{@render children?.()}</svelte:element>
