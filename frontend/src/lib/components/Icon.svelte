<!-- @component A drawn sign. It says nothing by itself, so what it stands on has a name. -->
<script lang="ts">
  const PATHS = {
    live: 'M1 8h3l2-5 3 10 2-5h4',
    insights: 'M2 14V9M6.5 14V5M11 14V8M15 14V2',
    builds: 'M8 1.5l6 3.2v6.6L8 14.5l-6-3.2V4.7zM2 4.7L8 8l6-3.3M8 8v6.5',
    tests: 'M2 9l4 4 8-10',
    images: 'M3 2h8l2 2v10H3zM6 2v3M8.5 2v3',
    caches: [
      'M2.5 4c0-1.4 2.5-2.3 5.5-2.3s5.5.9 5.5 2.3-2.5 2.3-5.5 2.3S2.5 5.4 2.5 4z',
      'M2.5 4v8c0 1.4 2.5 2.3 5.5 2.3s5.5-.9 5.5-2.3V4',
      'M2.5 8c0 1.4 2.5 2.3 5.5 2.3s5.5-.9 5.5-2.3',
    ].join(''),
    open: 'M3 5.5l5 5 5-5',
    fold: 'M8 3L3 8l5 5M13 3L8 8l5 5',
    out: 'M6.5 2H3v12h3.5M10 4.5L13.5 8 10 11.5M13.5 8H6.5',
    menu: 'M2 4h12M2 8h12M2 12h12',
    shut: 'M3 3l10 10M13 3L3 13',
    links: 'M6.5 9.5l3-3M7 4.5l1.6-1.6a3.2 3.2 0 0 1 4.5 4.5L11.5 9M9 11.5l-1.6 1.6a3.2 3.2 0 0 1-4.5-4.5L4.5 7',
    away: 'M4 12l8-8M6 4h6v6',
  };

  const { name }: { name: keyof typeof PATHS } = $props();
</script>

<svg class="icon" viewBox="0 0 16 16" aria-hidden="true"><path d={PATHS[name]} /></svg>
