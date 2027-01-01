<!-- @component One piece of software of a build: how what set it off came to it, or what it needs and what needs it.
On a phone the same is told in lines. -->
<script lang="ts">
  import type { Rebuilt, StepFailure } from '#lib/boundary';
  import { layout, type Link, type Node, type Origin, setOffBy, shortestWay, waysTo } from '#lib/dependencies';
  import { average } from '#lib/format';
  import DependencyGraph from './DependencyGraph.svelte';
  import Panel from './Panel.svelte';
  import Switch from './Switch.svelte';

  interface Props {
    /** The piece that is shown. */
    software: string;
    /** What the build made again, by name; null when it was not recorded. */
    made: Map<string, Rebuilt> | null;
    /** What set the piece off, as far as it is to be shown. */
    origins: Origin[];
    /** What stands in place of the causes; empty when they are known. */
    unknown: string;
    /** What needs what; null when it was not recorded. */
    needs: Link[] | null;
    failures: StepFailure[];
    /** The key of the origin that is pressed; empty for none. */
    picked: string;
    onchoose: (software: string) => void;
    onpick: (key: string) => void;
  }
  const { software, made, origins, unknown, needs, failures, picked, onchoose, onpick }: Props = $props();

  const CAUSES = 'Causes';
  const NEIGHBOURS = 'Neighbours';
  /** How many pieces, and how many columns of them, can be read at once. */
  const MANY = 40;
  const FAR = 7;
  /** How many neighbours stand on a side of the piece at first, and how many that it set off. */
  const SIDE = 18;
  const AFTER = 6;
  const LEFT = '+left';
  const RIGHT = '+right';

  /** What was chosen to be shown; empty until something was. */
  let show = $state('');
  /** The piece of which all neighbours are shown, and the one of which every way is. */
  let wholeOf = $state('');
  let everyOf = $state('');
  const whole = $derived(wholeOf === software);
  const every = $derived(everyOf === software);

  const view = $derived(show || (made?.size === 0 ? NEIGHBOURS : CAUSES));
  const own = $derived(made?.get(software));
  const links = $derived(needs ?? []);
  const title = $derived.by(() => {
    if (view === NEIGHBOURS) return `What ${software} needs, and what needs it`;
    return own ? `Why ${software} was made again` : software;
  });
  /** What stands in place of the graph; empty when there is one. */
  const none = $derived.by(() => {
    if (view === NEIGHBOURS) return needs ? '' : 'Not recorded';
    if (!made) return 'Not recorded';
    return own ? unknown : 'It was taken from the build caches, so nothing set it off.';
  });

  /** Some names, those that were made again and took the longest first. */
  const ranked = (names: string[]): string[] => {
    const rank = (name: string): number => made?.get(name)?.ms ?? (made?.has(name) ? 0 : -1);
    return [...new Set(names)].sort((a, b) => rank(b) - rank(a) || a.localeCompare(b));
  };
  const needed = $derived(ranked(links.flatMap(([from, to]) => (to === software ? [from] : []))));
  const users = $derived(ranked(links.flatMap(([from, to]) => (from === software ? [to] : []))));
  const after = $derived(ranked(setOffBy(software, origins, links)));

  /** The first of some names, and one that stands for the rest. */
  const some = (names: string[], few: number, rest: string): string[] =>
    whole || names.length <= few ? names : [...names.slice(0, few), rest];
  const leftOut = $derived({
    [LEFT]: needed.length - SIDE,
    [RIGHT]: view === CAUSES ? after.length - AFTER : users.length - SIDE,
  });

  const before = $derived(waysTo(software, origins, links, true));
  const behind = $derived(some(after, AFTER, RIGHT).map((to): Link => [software, to]));
  const all = $derived(layout([...before, ...behind]));
  /** How many pieces there are with every way drawn. */
  const pieces = $derived.by(() => {
    const keys = new Set(origins.map(({ key }) => key));
    return new Set([software, ...after, ...before.flat()].filter((name) => !keys.has(name))).size;
  });
  const tooMany = $derived(pieces > MANY || all.columns.length > FAR);
  const drawn = $derived.by(() => {
    if (view === CAUSES) {
      return tooMany && !every ? layout([...waysTo(software, origins, links, false), ...behind]) : all;
    }
    const sides = [
      ...some(needed, SIDE, LEFT).map((from): Link => [from, software]),
      ...some(users, SIDE, RIGHT).map((to): Link => [software, to]),
    ];
    return sides.length > 0 ? layout(sides) : { columns: [[software]], links: [] };
  });

  function nodeOf(name: string): Node {
    const origin = origins.find(({ key }) => key === name);
    if (origin) {
      const press = (): void => {
        onpick(name);
      };
      return {
        name: origin.name,
        look: 'origin',
        says: '',
        took: '',
        failed: false,
        pressed: name === picked,
        onpress: press,
      };
    }
    if (name === LEFT || name === RIGHT) {
      const more = `+${String(leftOut[name])} more`;
      return { name: more, look: 'more', says: '', took: '', failed: false, onpress: () => (wholeOf = software) };
    }
    const piece = made?.get(name);
    const failed = failures.some((failure) => failure.software === name);
    const says = [made && (piece ? 'made again' : 'reused'), failed && 'failed'].filter(Boolean).join(', ');
    return {
      name,
      look: piece ? 'made' : 'reused',
      says,
      took: piece && piece.ms !== null ? average(piece.ms) : '',
      failed,
      pressed: name === software,
      onpress: () => {
        onchoose(name);
      },
    };
  }

  /** What the looks in the graph mean, those that are in view. */
  const key = $derived.by(() => {
    const looks = new Set(drawn.columns.flat().map((name) => nodeOf(name).look));
    return [
      { look: 'origin', word: 'what set it off' },
      { look: 'made', word: 'made again' },
      { look: 'reused', word: made ? 'reused' : 'not known whether made again' },
    ].filter(({ look }) => looks.has(look as Node['look']));
  });
</script>

{#snippet took()}{own && own.ms !== null ? `${average(own.ms)} of steps` : 'time not recorded'}{/snippet}
{#snippet choice()}
  <Switch label="Show" options={[CAUSES, NEIGHBOURS]} chosen={view} onchoose={(one: string) => (show = one)} />
{/snippet}

<Panel {title} figure={own ? took : undefined} controls={choice}>
  {#if none}
    <p class="missing">{none}</p>
  {:else}
    <div class="wide">
      <DependencyGraph label={`Dependencies of ${software}`} layout={drawn} {nodeOf} />
      <ul class="key" aria-label="Key">
        {#each key as { look, word } (look)}<li><i class={look}></i>{word}</li>{/each}
      </ul>
      {#if view === CAUSES && tooMany}
        <button class="button" onclick={() => (everyOf = every ? '' : software)}>
          {every ? 'Only the shortest paths' : `All ${String(pieces)} pieces`}
        </button>
      {/if}
    </div>
    <div class="narrow">
      {#if view === NEIGHBOURS}
        {#each [{ label: 'Needs', names: needed }, { label: 'Needed by', names: users }] as { label, names } (label)}
          <h3>{label}</h3>
          {#if names.length === 0}
            <p class="missing">Nothing</p>
          {:else}
            <ul class="ways" aria-label={label}>
              {#each names as name (name)}
                <li>
                  <button
                    class="button"
                    onclick={() => {
                      onchoose(name);
                    }}
                  >
                    {name}
                  </button>
                </li>
              {/each}
            </ul>
          {/if}
        {/each}
      {:else}
        <ul class="list" aria-label={`Causes of ${software}`}>
          {#each origins as origin (origin.key)}
            <li class="row">
              <button
                class="pill"
                aria-pressed={origin.key === picked}
                onclick={() => {
                  onpick(origin.key);
                }}
              >
                {origin.name}
              </button>
              {#each shortestWay(origin, software, links) as name (name)}
                <span class="minor">→</span>
                <button
                  class="button"
                  onclick={() => {
                    onchoose(name);
                  }}
                >
                  {name}
                </button>
              {/each}
            </li>
          {/each}
        </ul>
      {/if}
    </div>
  {/if}
</Panel>
