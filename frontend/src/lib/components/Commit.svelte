<!-- @component The commit that something was built from: its number and the first line of its message, or that
message alone. -->
<script lang="ts">
  import type { Commit } from '#lib/boundary';
  import { shortCommit } from '#lib/names';

  interface Props {
    commit: Commit | null;
    /** Whether only the message is shown. The number then stands for one that is not known. */
    brief?: boolean;
  }
  const { commit, brief = false }: Props = $props();
</script>

{#if !brief}
  <span class="commit">
    <span title={commit?.id}>commit <span class="mono">{shortCommit(commit?.id ?? null)}</span></span>
    {#if commit}
      <span class={['cut', commit.message === null ? 'minor' : 'second']} title={commit.message}>
        {commit.message ?? 'message not recorded'}
      </span>
    {/if}
  </span>
{:else if commit?.message}
  <span class="cut second" title={commit.message}>{commit.message}</span>
{:else if commit}
  <span class="mono" title={commit.id}>{shortCommit(commit.id)}</span>
{/if}
