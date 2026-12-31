import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { HtmlLogParser } from './html';

const fixture = readFileSync(new URL('../../../tests/fixtures/progressive-html.txt', import.meta.url), 'utf8');

describe('annotated console (real chunk of a parallel pipeline)', () => {
  const events = new HtmlLogParser().feed(fixture);
  const nodes = events.filter((e) => e.type === 'node');
  const lines = events.filter((e) => e.type === 'line');

  it('finds the pipeline nodes with their nesting and labels', () => {
    const branch = nodes.find((n) => n.label === 'Branch: raspberrypi0-wifi')!;
    const stage = nodes.find((n) => n.label === 'image (raspberrypi0-wifi)')!;
    expect(branch.name).toBe('{ (Branch: raspberrypi0-wifi)');
    expect(stage.enclosingId).not.toBeNull();
    expect(nodes.find((n) => n.name === 'sh')).toMatchObject({ startId: null });
  });

  it('attributes each line to the node that wrote it, with its time, entities decoded and links reduced to text', () => {
    const running = lines.find((l) => l.text.startsWith('Running on'))!;
    expect(running).toMatchObject({ text: 'Running on build-agent in /ws', t: Date.parse('2026-12-31T10:06:38.055Z') });
    const node = nodes.find((n) => n.name === 'node')!;
    expect((running as { node: number }).node).toBe(node.id);
    const git = lines.find((l) => l.text.includes('--resolve-git-dir /ws'))!;
    expect((git as { text: string }).text).toBe(' > git rev-parse --resolve-git-dir /ws/.git # timeout=10');
    const url = lines.find((l) => l.text.includes('example.invalid/layer.git #'))!;
    expect((url as { text: string }).text).toContain(
      'remote.origin.url https://example.invalid/layer.git # timeout=10',
    );
  });

  it('gives the lines before the pipeline starts no node and no time', () => {
    expect(lines[0]).toMatchObject({ node: null, t: null, text: 'Started by user ci' });
  });

  it('gives a later chunk with no wrapper to the node that was writing when the last one ended', () => {
    const parser = new HtmlLogParser();
    parser.feed(fixture);
    const last = [...parser.feed('')];
    expect(last).toEqual([]);
    const more = parser.feed(
      '<span class="timestamp"><b>10:23:05</b> </span><span style="display: none">[2026-12-31T10:23:05.994Z]</span>' +
        ' NOTE: Running task 1 of 2\n',
    );
    expect(more).toHaveLength(1);
    expect(more[0]).toMatchObject({
      type: 'line',
      text: 'NOTE: Running task 1 of 2',
      t: Date.parse('2026-12-31T10:23:05.994Z'),
    });
    const lastWriter = [...fixture.matchAll(/pipeline-node-(\d+)/g)].at(-1)![1];
    expect((more[0] as { node: number | null }).node).toBe(Number(lastWriter));
  });

  it('resumes across a chunk boundary in the middle of a line', () => {
    const cut = fixture.indexOf('No credentials specified') + 5;
    const parser = new HtmlLogParser();
    const joined = [...parser.feed(fixture.slice(0, cut)), ...parser.feed(fixture.slice(cut))];
    expect(joined.filter((e) => e.type === 'line').map((e) => (e as { text: string }).text)).toEqual(
      lines.map((e) => (e as { text: string }).text),
    );
  });
});

describe('annotated console (small inputs)', () => {
  const texts = (html: string) =>
    new HtmlLogParser().feed(html).map((e) => (e as { text: string }).text);

  it('decodes named and numeric entities', () => {
    expect(texts('a &lt;b&gt; &amp; &quot;q&quot; &apos;s&apos;&nbsp;x &#65;&#x42;&#X43;\n')).toEqual([
      'a <b> & "q" \'s\' x ABC',
    ]);
  });

  it('breaks the line at a line break tag and drops the other inline tags', () => {
    expect(texts('one<br>two <b>bold</b> <a href="x">link</a>\n')).toEqual(['one', 'two bold link']);
  });

  it('strips terminal colour codes and the carriage return of a Windows line end', () => {
    expect(texts('\u001b[32mgreen\u001b[0m\r\n')).toEqual(['green']);
  });

  it('keeps text inside a span it does not know with the line around it', () => {
    expect(texts('a<span class="x">b</span><span>c</span>\n')).toEqual(['abc']);
  });

  it('gives a line no time when the stamp does not parse, and keeps the text after it whole', () => {
    const events = new HtmlLogParser().feed('<span style="display: none">[garbage]</span>text\n');

    expect(events).toEqual([{ type: 'line', node: null, t: null, text: 'text' }]);
  });

  it('gives text after a node closed in the same chunk to no node', () => {
    const events = new HtmlLogParser().feed('<span class="pipeline-node-3">in\n</span>after\n');

    expect(events).toEqual([
      { type: 'line', node: 3, t: null, text: 'in' },
      { type: 'line', node: null, t: null, text: 'after' },
    ]);
  });

  it('reads a node name that holds a nested span', () => {
    const events = new HtmlLogParser().feed(
      '<span class="pipeline-new-node" nodeId="5" startId="4" enclosingId="2" label="L">[Pipeline] <span>sh</span></span>',
    );

    expect(events).toEqual([{ type: 'node', id: 5, startId: 4, enclosingId: 2, label: 'L', name: 'sh' }]);
  });
});
