/** The names that the pages give to what the server only marks. Pure. */
import type {
  Build,
  BuildPlace,
  Holder,
  HolderMachine,
  MachineWork,
  Product,
  ProjectEntry,
  Run,
  TestRun,
} from './boundary';
import { moment } from './format';

/** A kind of machine; the server says `-` for one that is not known. */
export const machineName = (machine: string): string => (machine === '-' ? 'Unknown machine' : machine);

/** What a project makes for a kind of machine. */
export const productsOf = ({ machines }: ProjectEntry, machine: string): Product[] =>
  machines.filter((of) => of.machine === machine).flatMap(({ products }) => products);

/** The product to show of several: the one picked, else the first that is an image, else the first. */
export const productShown = (products: Product[], picked: string): string | undefined =>
  (products.find(({ name }) => name === picked) ?? products.find(({ image }) => image) ?? products.at(0))?.name;

/** The whole number of a commit at the end of a name, with what joins it to the name before it. */
const COMMIT = /((?<=.)[-_.])?(?<![0-9a-f])([0-9a-f]{7})(?:[0-9a-f]{33}|[0-9a-f]{57})$/;

/** The whole name of a job, folders and all. Jenkins writes a branch with its slashes escaped. */
export function wholeJobName(job: string): string {
  try {
    return decodeURIComponent(job);
  } catch {
    // Only an address that somebody typed holds such a name.
    return job;
  }
}

/**
 * The last part of a job's name, without the commit's number that a name may end with; where there is nothing else, the
 * 7 characters that tell a commit from others.
 */
export const jobName = (job: string): string =>
  wholeJobName(job)
    .replace(/^.*\//, '')
    .replace(COMMIT, (_whole, joint: string | undefined, short: string) => (joint === undefined ? short : ''));

/** The number of a run, from what it goes by in addresses. */
export const runNumber = (run: string): string => `#${run.replace(/~.*$/, '')}`;

/** A run by the last part of its job's name and its number: "orchard #19". */
export const runName = (job: string, run: string): string => `${jobName(job)} ${runNumber(run)}`;

/** A past run with the time it started: "orchard #19, 14 Jan 2030, 09:00". */
export const runAt = ({ job, run, at }: { job: string; run: string; at: number }): string =>
  `${runName(job, run)}, ${moment(at)}`;

/** The same where there is no room for a long name of a job. The number is never cut. */
export const shortRunName = (job: string, run: string): string =>
  `${jobName(job).replace(/^(.{24}).+$/, '$1…')} ${runNumber(run)}`;

/** A run by the whole name of its job. */
export const wholeRunName = (job: string, run: string): string => `${wholeJobName(job)} ${runNumber(run)}`;

/** A commit, as far as it takes to tell it from others. */
export const shortCommit = (commit: string | null): string => commit?.slice(0, 7) ?? 'not recorded';

/** A test's name as words, and the tag that its parameters are. */
export interface ResultName {
  words: string;
  tag: string;
}

/** Makes a test's name readable: `test_dry_run[TST034]` is "Dry run" with the tag "TST034". */
export function resultName(name: string): ResultName {
  const bracket = `${name}[`.indexOf('[');
  const words = name
    .slice(0, bracket)
    .replace(/^.*::/, '')
    .replace(/^test_/, '')
    .replaceAll('_', ' ');
  return { words: words.charAt(0).toUpperCase() + words.slice(1), tag: name.slice(bracket + 1).replace(/\]$/, '') };
}

/** The same as one text: "Dry run TST034". */
export function wholeResultName(name: string): string {
  const { words, tag } = resultName(name);
  return `${words} ${tag}`.trim();
}

/** A step of a build as words. */
export const stepName = (step: string): string => step.replaceAll('_', ' ');

/** The file that a test is in, without its folders; empty when its id does not tell. */
export const testFile = (test: string): string => /^(?:.*\/)?([^/:]+\.[^/:]+)::/.exec(test)?.[1] ?? '';

/** A build or a test run of a run. */
export type Part = Build | TestRun;

/** Tells a build from a test run. */
export const isBuild = (part: Part): part is Build => 'products' in part;

/** A part with the name that tells it from the others of its kind of machine. */
export interface Named {
  part: Part;
  /** The pipeline's word for it, with a number where that is not enough: "Build 2". */
  name: string;
  /** The kind of machine. */
  machine: string;
  /** The name of the test run that a build was made in; empty for any other part. */
  during: string;
}

/** The parts of a run for one kind of machine. */
export interface Lane {
  machine: string;
  parts: Named[];
}

const startOf = (part: Part): number => {
  if (part.state === 'waiting' || part.state === 'notrun') return Infinity;
  return part.startedAt ?? 0;
};
const inside = (part: Part): string | null => (isBuild(part) ? part.inside : null);

/** Every part of a run that no test run made, by its start; those that have not started are at the end. */
const planned = (run: Run): Part[] =>
  [...run.builds, ...run.tests]
    .filter((part) => inside(part) === null)
    .sort((a, b) => Math.sign(startOf(a) - startOf(b)) || 0);

/** The part of a run to look at first: the last that failed, else the last that started, else the last. */
export function firstChoice(run: Run): string {
  const all = planned(run);
  const last = [
    all.filter(({ state }) => state === 'failed'),
    all.filter((part) => startOf(part) !== Infinity),
    all,
  ].flatMap((parts) => parts.slice(-1));
  return last.map(({ part }) => part).find(Boolean) ?? '';
}

/**
 * The parts of a run by kind of machine, the unknown one last, in the order they ran.
 * A build that a test run made follows that test run.
 */
export function lanes(run: Run): Lane[] {
  const all: Part[] = [...run.builds, ...run.tests];
  const machines = [...new Set(all.map(({ machine }) => machine ?? '-'))].sort(
    (a, b) => Number(a === '-') - Number(b === '-') || a.localeCompare(b),
  );
  return machines.map((of) => {
    const own = all
      .filter(({ machine }) => (machine ?? '-') === of)
      .sort((a, b) => Math.sign(startOf(a) - startOf(b)) || 0);
    const machine = machineName(of);
    const ordered = own
      .filter((part) => inside(part) === null)
      .flatMap((part) => [part, ...own.filter((other) => inside(other) === part.part)]);
    const parts: Named[] = [];
    for (const part of ordered) {
      const before = parts.filter((other) => other.part.label === part.label).length;
      const name = before === 0 ? part.label : `${part.label} ${String(before + 1)}`;
      const during = parts.find((other) => other.part.part === inside(part))?.name ?? '';
      parts.push({ part, name, machine, during });
    }
    return { machine, parts };
  });
}

/** The parts of a run with their names. */
const named = (run: Run): Named[] => lanes(run).flatMap(({ parts }) => parts);

/** The part that one of these keys names, the first that does; else the one to look at first. */
export const chosenPart = (run: Run, ...keys: Array<string | undefined>): Named | undefined =>
  [...keys, firstChoice(run)].flatMap((key) => named(run).filter(({ part }) => part.part === key)).at(0);

/** The build before one of a run: its run, or which it is where that is the same run. */
export function buildBefore(run: Run, { job, run: number, part }: BuildPlace): string {
  const own = job === run.job && number === run.run && named(run).find((one) => one.part.part === part);
  return own ? `${own.name} of this run` : shortRunName(job, number);
}

/** The part of a run that a machine works on: "Build apple"; empty where none of these runs has it. */
export const partName = ({ job, run, part }: MachineWork, runs: Run[]): string =>
  runs
    .filter((one) => one.job === job && one.run === run)
    .flatMap((one) => named(one))
    .filter((one) => one.part.part === part)
    .map(({ name, machine }) => `${name} ${machine}`)
    .join('');

function user(machine: HolderMachine, run: Run): string {
  if (machine.offline) return 'offline';
  if (machine.job === null || machine.run === null) return 'in use';
  const own = machine.job === run.job && machine.run === run.run;
  const by = named(run).find(({ part }) => own && part.part === machine.part);
  return `in use by ${by ? `${by.name} ${by.machine}` : shortRunName(machine.job, machine.run)}`;
}

/** What a part of a run waits for, or waited for; `after` is the word that stands before the parts it follows. */
export function holderName(holder: Holder, run: Run, part: Part, after: 'after' | 'for'): string {
  if (holder.kind === 'jenkins') return holder.text || 'for what is not recorded';
  if (holder.kind === 'machine') {
    return `for ${holder.machines.map((machine) => `${machine.name}, ${user(machine, run)}`).join(' or ')}`;
  }
  const all = named(run);
  const before = holder.parts
    .flatMap((key) => all.filter((other) => other.part.part === key))
    .map((other) => (other.part.machine === part.machine ? other.name : `${other.name} ${other.machine}`));
  return `${after} ${before.join(' and ')}`;
}

/** What a part waits for, or waited for, as the end of a sentence that says so. */
export function holderEnding(holder: Holder, run: Run, part: Part, after: 'after' | 'for'): string {
  if (holder.kind !== 'jenkins') return ` ${holderName(holder, run, part, after)}`;
  return holder.text ? `: ${holder.text}` : '; for what is not recorded';
}
