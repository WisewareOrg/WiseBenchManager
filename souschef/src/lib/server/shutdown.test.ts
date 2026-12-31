import { EventEmitter } from 'node:events';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { endStreams, exitWhenTold, trackStream } from './shutdown';

/** A process stand-in that records its exit code. */
class MockProcess extends EventEmitter {
  exits: number[] = [];

  exit(code: number): void {
    this.exits.push(code);
  }
}

afterEach(() => {
  vi.useRealTimers();
});

describe('exitWhenTold', () => {
  it('stops the streams and the loop on SIGTERM and exits within the grace time', () => {
    vi.useFakeTimers();
    const proc = new MockProcess();
    const stop = vi.fn();
    exitWhenTold(proc, stop, 3000);
    proc.emit('SIGTERM');
    expect(stop).toHaveBeenCalledOnce();
    expect(proc.exits).toEqual([]);
    vi.advanceTimersByTime(3000);
    expect(proc.exits).toEqual([0]);
  });

  it('exits at once when the adapter reports the server closed', () => {
    const proc = new MockProcess();
    exitWhenTold(proc, vi.fn(), 3000);
    proc.emit('sveltekit:shutdown');
    expect(proc.exits).toEqual([0]);
  });
});

describe('endStreams', () => {
  it('ends the streams still open and not those already over', () => {
    const open = vi.fn();
    const over = vi.fn();
    trackStream(open);
    trackStream(over)();
    endStreams();
    expect(open).toHaveBeenCalledOnce();
    expect(over).not.toHaveBeenCalled();
    endStreams();
    expect(open).toHaveBeenCalledTimes(2);
  });
});
