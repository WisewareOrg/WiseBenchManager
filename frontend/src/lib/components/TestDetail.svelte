<!-- @component A test in full: its file, how long it took in every past run, and why it failed where it did. -->
<script lang="ts">
  import { resolve } from '$app/paths';
  import { ask } from '#lib/ask';
  import { getTest, type PastResult, type Reliability } from '#lib/boundary';
  import { moment } from '#lib/format';
  import { getLive } from '#lib/live.svelte';
  import { resultName, runAt, testFile } from '#lib/names';
  import { testPage } from '#lib/paths';
  import { endedIn, fails, meaningsOf } from '#lib/results';
  import Key from './Key.svelte';
  import OutcomeBars from './OutcomeBars.svelte';
  import Reason from './Reason.svelte';
  import RunName from './RunName.svelte';
  import StandsOut from './StandsOut.svelte';

  const { project, machine, result }: { project: string; machine: string; result: Reliability } = $props();
  const live = getLive();

  const test = $derived(result.test);
  const answer = live.ask(() => ask(getTest(project, machine, test)));
  const history = $derived(answer.latest);
  /** The newest first. */
  const failures = $derived(history?.results.filter(fails).reverse() ?? []);
  const label = (of: PastResult): string => [runAt(of), ...endedIn(of.outcome, of.ms)].join(', ');
</script>

<div class="card">
  <p class="minor" title={test}>{testFile(test)}</p>
  {#if history === null}
    <p class="missing">This history cannot be read.</p>
  {:else if history}
    <p class="caption">
      {`Time in each run; passed in ${String(result.passes)} of ${String(result.runs)} ${result.runs === 1 ? 'run' : 'runs'}`}
    </p>
    <OutcomeBars
      title={`Time of ${resultName(result.name).words} in each run`}
      bars={history.results.map((of) => ({ says: label(of), outcome: of.outcome, ms: of.ms }))}
    />
    <Key meanings={meaningsOf(history.results)} />
    {#if failures.length > 0}
      <ul class="failures" aria-label="Failures">
        {#each failures as { job, run, part, at, reason }, i (i)}
          <li>
            <div class="facts">
              <StandsOut look="red" class="chip">
                <a href={resolve(testPage(job, run, part, test))}><RunName {job} {run} /></a>
              </StandsOut>
              <time class="minor">{moment(at)}</time>
            </div>
            <Reason text={reason ?? 'reason not recorded'} />
          </li>
        {/each}
      </ul>
    {:else}
      <p class="missing">None failed.</p>
    {/if}
  {/if}
</div>
