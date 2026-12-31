/**
 * Reads Jenkins' annotated console (`logText/progressiveHtml`) into events. Unlike plain text, this form says which
 * pipeline node wrote each line, so parallel branches never mix, and it can be resumed from a byte offset.
 */

/** What the console says: a pipeline node opening, or one line of text written by a node. */
export type LogEvent =
  | { type: 'node'; id: number; startId: number | null; enclosingId: number | null; label: string | null; name: string }
  | { type: 'line'; node: number | null; t: number | null; text: string };

const TAG = /<(\/?)(span|a|b|i|u|em|strong|br)\b([^>]*)>/gi;
const ENTITY = /&(#x[0-9a-f]+|#\d+|lt|gt|amp|quot|apos|nbsp);/gi;
const ANSI = new RegExp(`${String.fromCharCode(27)}\\[[0-9;?]*[A-Za-z]`, 'g');

function unescapeHtml(s: string): string {
  return s.replace(ENTITY, (_, e: string) => {
    switch (e.toLowerCase()) {
      case 'lt':
        return '<';
      case 'gt':
        return '>';
      case 'amp':
        return '&';
      case 'quot':
        return '"';
      case 'apos':
        return "'";
      case 'nbsp':
        return ' ';
      default:
        return String.fromCodePoint(e[1] === 'x' || e[1] === 'X' ? parseInt(e.slice(2), 16) : parseInt(e.slice(1), 10));
    }
  });
}

function attr(attrs: string, name: string): string | null {
  const m = new RegExp(`\\b${name}="([^"]*)"`).exec(attrs);
  return m ? unescapeHtml(m.at(1)!) : null;
}

type Frame =
  | { kind: 'node-out'; node: number }
  | { kind: 'new-node'; event: LogEvent & { type: 'node' } }
  | { kind: 'timestamp' }
  | { kind: 'hidden' }
  | { kind: 'other' };

/** Reads Jenkins' annotated console into events. Stateful so a chunk may end mid-line and the next resume it. */
export class HtmlLogParser {
  private stack: Frame[] = [];
  /** The node whose output was last seen; a later chunk carries no wrapper until the node changes. */
  private current: number | null = null;
  /** A node's output closed in this chunk, so plain text after it is not a continuation. */
  private closedInChunk = false;
  private t: number | null = null;
  private line = '';
  private hidden = '';
  /** Jenkins puts one space between the timestamp and the text. */
  private afterStamp = false;
  private nodeText = '';

  feed(html: string): LogEvent[] {
    const out: LogEvent[] = [];
    this.closedInChunk = false;
    let pos = 0;
    TAG.lastIndex = 0;
    for (let m = TAG.exec(html); m; m = TAG.exec(html)) {
      this.text(html.slice(pos, m.index), out);
      pos = TAG.lastIndex;
      const [closing, tag, attrs] = [m.at(1)!, m.at(2)!, m.at(3)!];
      if (tag.toLowerCase() === 'br') {
        this.text('\n', out);
      } else if (tag.toLowerCase() !== 'span') {
        continue;
      } else if (closing) {
        this.close(out);
      } else {
        this.open(attrs);
      }
    }
    this.text(html.slice(pos), out);
    return out;
  }

  private open(attrs: string): void {
    const cls = attr(attrs, 'class') ?? '';
    const number = /(?:^|\s)pipeline-node-(\d+)(?:\s|$)/.exec(cls);
    if (number) {
      this.current = Number(number[1]);
      this.stack.push({ kind: 'node-out', node: Number(number[1]) });
    } else if (/(?:^|\s)pipeline-new-node(?:\s|$)/.test(cls)) {
      const num = (n: string) => (attr(attrs, n) === null ? null : Number(attr(attrs, n)));
      this.nodeText = '';
      this.stack.push({
        kind: 'new-node',
        event: {
          type: 'node',
          id: num('nodeId')!,
          startId: num('startId'),
          enclosingId: num('enclosingId'),
          label: attr(attrs, 'label'),
          name: '',
        },
      });
    } else if (/(?:^|\s)timestamp(?:\s|$)/.test(cls)) {
      this.stack.push({ kind: 'timestamp' });
    } else if (/display:\s*none/.test(attr(attrs, 'style') ?? '')) {
      this.hidden = '';
      this.stack.push({ kind: 'hidden' });
    } else {
      this.stack.push({ kind: 'other' });
    }
  }

  private close(out: LogEvent[]): void {
    const frame = this.stack.pop();
    if (frame?.kind === 'node-out') this.closedInChunk = true;
    if (frame?.kind === 'hidden') {
      const t = Date.parse(this.hidden.replace(/^\[|\]$/g, '').trim());
      this.t = Number.isNaN(t) ? null : t;
      this.afterStamp = true;
    } else if (frame?.kind === 'new-node') {
      const name = this.nodeText.replace(/^\[Pipeline\]\s*/, '').trim();
      out.push({ ...frame.event, name });
    }
  }

  private text(raw: string, out: LogEvent[]): void {
    if (!raw) return;
    const top = this.stack.at(-1);
    if (top?.kind === 'timestamp') return;
    if (top?.kind === 'hidden') {
      this.hidden += unescapeHtml(raw);
      return;
    }
    if (top?.kind === 'new-node' || this.stack.some((f) => f.kind === 'new-node')) {
      this.nodeText += unescapeHtml(raw);
      return;
    }
    const owner = [...this.stack]
      .reverse()
      .find((f): f is Extract<Frame, { kind: 'node-out' }> => f.kind === 'node-out');
    const node = owner ? owner.node : this.closedInChunk ? null : this.current;
    let decoded = unescapeHtml(raw).replace(ANSI, '');
    if (this.afterStamp) {
      this.afterStamp = false;
      if (decoded.startsWith(' ')) decoded = decoded.slice(1);
    }
    const parts = decoded.split('\n');
    for (let i = 0; i < parts.length; i++) {
      this.line += parts[i];
      if (i < parts.length - 1) {
        out.push({ type: 'line', node, t: this.t, text: this.line.replace(/\r$/, '') });
        this.line = '';
        this.t = null;
      }
    }
  }
}
