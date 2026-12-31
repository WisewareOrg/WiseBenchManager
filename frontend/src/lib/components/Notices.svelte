<!-- @component Banners for a lost live connection, for Jenkins not answering and for runs that cannot be read. -->
<script lang="ts">
  import { ago } from '#lib/format';
  import { clock } from '#lib/words';
  import { getLive } from '#lib/live.svelte';
  import Mark from './Mark.svelte';

  const live = getLive();
  const core = $derived(live.core!);
  const first = $derived(core.unread.at(0));
</script>

{#if live.lost}
  <div class="notice old" role="status">
    <Mark state="unstable" />
    <span>
      <b>Not updating.</b> This page {live.connected ? 'has heard nothing from the service for' : 'lost its connection'}
      {Math.max(1, Math.round((live.now - live.heard) / 1000))} s and is reconnecting. What you see is from {clock(
        live.heard,
      )}.
    </span>
  </div>
{/if}
{#if !core.jenkins.ok}
  <div class="notice {core.jenkins.at ? 'old' : 'bad'}" role="status">
    <Mark state={core.jenkins.at ? 'unstable' : 'failed'} />
    <span>
      <b>{core.jenkins.error ?? 'Jenkins is not answering'}.</b>
      {#if core.jenkins.at}Showing what it said at {clock(core.jenkins.at)}, {ago(core.jenkins.at, live.now)}. Trying
        again every few seconds.{:else}No runs have been read since this service started. Trying again every few
        seconds.{/if}
    </span>
  </div>
{/if}
{#if core.jenkins.ok && first}
  <div class="notice old" role="status">
    <Mark state="unstable" />
    <span>
      <b>
        {first.job} #{first.number}
        {core.unread.length > 1 ? `and ${String(core.unread.length - 1)} more` : ''} cannot be read.
      </b>
      {first.error}. What cannot be read shows as it last was, or not at all. Trying again every few seconds.
    </span>
  </div>
{/if}
