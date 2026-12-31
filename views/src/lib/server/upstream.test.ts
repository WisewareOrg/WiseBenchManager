import { describe, expect, it } from 'vitest';
import { Jenkins } from './jenkins';
import { cachedSource } from './upstream';

describe('an upstream that goes away and comes back', () => {
	it('serves the last good value as stale, names no address, then recovers', async () => {
		let up = true;
		const mock = (async () => {
			if (!up) throw new TypeError('fetch failed: connect ECONNREFUSED 10.1.2.3:8080');
			return new Response(JSON.stringify({ n: 1 }), { status: 200 });
		}) as typeof fetch;
		const jenkins = new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'secret-pw' }, mock);
		const source = cachedSource('Jenkins', 0, async () => (await jenkins.json<{ n: number }>('/x'))!);

		const first = await source();
		expect(first).toMatchObject({ ok: true, data: { n: 1 } });

		up = false;
		const down = await source();
		expect(down.ok).toBe(false);
		if (!down.ok) {
			expect(down.error).toBe('Jenkins is unreachable');
			expect(JSON.stringify(down)).not.toMatch(/10\.1\.2\.3|secret-pw|ECONNREFUSED/);
			expect(down.stale?.data).toEqual({ n: 1 });
		}

		up = true;
		expect((await source()).ok).toBe(true);
	});

	it('maps an HTTP error to a message with the status only', async () => {
		const mock = (async () => new Response('', { status: 503 })) as typeof fetch;
		const j = new Jenkins({ url: 'http://jenkins.invalid', user: 'u', password: 'p' }, mock);
		await expect(j.json('/x')).rejects.toThrow('Jenkins answered HTTP 503');
	});
});
