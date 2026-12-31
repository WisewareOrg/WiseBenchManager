<!--
  @component The first and largest thing on a page: one sentence that answers the page's question, one line of
  evidence, the failing tests as links and, when several things are wrong, one line for each.
-->
<script lang="ts">
  import { resolve } from '$app/paths';
  import type { Lead } from '#lib/lead';
  import Mark from './Mark.svelte';

  const { lead }: { lead: Lead } = $props();
</script>

<section class="lead {lead.tone}" data-key="lead">
  {#if lead.tone === 'fail' || lead.tone === 'ok'}
    <span class="lead-mark"><Mark state={lead.tone === 'fail' ? 'failed' : 'passed'} /></span>
  {/if}
  <div class="lead-say">
    <h2 class="lead-title">{lead.title}</h2>
    {#if lead.sub.length}
      <p>
        {#each lead.sub as part, i (i)}
          {#if typeof part === 'string'}{part}{:else}<a class="link" href={resolve(part.href)}>{part.text}</a>{/if}
        {/each}
      </p>
    {/if}
    {#if lead.lines.length}
      <ul class="lead-lines">
        {#each lead.lines as line (line.title)}
          <li>
            <b>{line.title}</b>
            <span>
              {#each line.sub as part, i (i)}
                {#if typeof part === 'string'}{part}{:else}<a class="link" href={resolve(part.href)}>
                    {part.text}
                  </a>{/if}
              {/each}
            </span>
          </li>
        {/each}
      </ul>
    {/if}
    {#if lead.chips.length}
      <div class="relate lead-list">
        {#each lead.chips as chip (chip.href)}
          <a class="chipx" href={resolve(chip.href)}>
            {chip.name}{#if chip.tag}
              <span class="tag">{chip.tag}</span>{/if}
          </a>
        {/each}
        {#if lead.more}<span>and {lead.more} more</span>{/if}
      </div>
    {/if}
  </div>
  {#if lead.right}<p class="lead-right"><b>{lead.right.figure}</b> {lead.right.words}</p>{/if}
</section>
