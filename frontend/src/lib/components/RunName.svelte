<!-- @component A run by its job and number. A long name of a job is cut, and the number never is. -->
<script lang="ts">
  import { jobName, runNumber } from '#lib/names';

  const { job, run }: { job: string; run: string } = $props();
</script>

<span class="run-name" title={`${decodeURIComponent(job)} ${runNumber(run)}`}>
  <span class="cut">{jobName(job)}</span><span>{` ${runNumber(run)}`}</span>
</span>
