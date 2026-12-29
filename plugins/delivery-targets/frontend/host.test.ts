/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { afterEach, describe, expect, test, vi } from 'vitest';
import { _resetNoteTargetsForTest, deletePreset, followerCounts, followerHosts, initApi, isAvailable, listPresets, MAX_NOTE_IDS, NOTE_CACHE_LIMIT, noteTargets, NOTE_BATCH_DELAY_MS, PARENT_RETRY_MS, parentTargets, savePreset, searchServers, SEARCH_LIMIT } from './host.js';

type Api = Parameters<typeof isAvailable>[0];

describe('delivery-targets isAvailable', () => {
	test('true only when the backend route answers available: true', async () => {
		const calls: string[] = [];
		const api = (async (endpoint: string) => {
			calls.push(endpoint);
			return { available: true };
		}) as Api;
		expect(await isAvailable(api)).toBe(true);
		expect(calls).toEqual(['plugin/delivery-targets/available']);
	});

	test('false when the route is missing (backend disabled)', async () => {
		const api = (async () => {
			throw new Error('404');
		}) as Api;
		expect(await isAvailable(api)).toBe(false);
	});

	test('false when the answer is not available: true', async () => {
		const api = (async () => ({ available: 'yes' })) as Api;
		expect(await isAvailable(api)).toBe(false);
	});

	test('false when the backend does not answer in time', async () => {
		const api = ((_e: string, _p?: Record<string, unknown>, options?: { signal?: AbortSignal }) => new Promise((_resolve, reject) => {
			options?.signal?.addEventListener('abort', () => reject(new Error('aborted')));
		})) as Api;
		expect(await isAvailable(api, 20)).toBe(false);
	});
});

describe('delivery-targets searchServers', () => {
	test('asks only for servers that respond and are neither suspended nor blocked', async () => {
		const seen: Record<string, unknown>[] = [];
		initApi((async (endpoint: string, params?: Record<string, unknown>) => {
			expect(endpoint).toBe('federation/instances');
			seen.push(params ?? {});
			return [{ host: 'a.example', name: 'A' }, { host: 'b.example', name: '' }, { host: 'c.example' }];
		}) as Api);
		expect(await searchServers(' a ')).toEqual([{ host: 'a.example', name: 'A' }, { host: 'b.example', name: null }, { host: 'c.example', name: null }]);
		expect(seen[0]).toMatchObject({ host: 'a', limit: SEARCH_LIMIT, notResponding: false, suspended: false, blocked: false });
	});

	test('returns nothing for an empty query or a failed call', async () => {
		initApi((async () => {
			throw new Error('boom');
		}) as Api);
		expect(await searchServers('  ')).toEqual([]);
		expect(await searchServers('a')).toEqual([]);
	});
});

describe('delivery-targets followerHosts', () => {
	test('reads the list from the backend and drops malformed rows', async () => {
		const calls: string[] = [];
		initApi((async (endpoint: string) => {
			calls.push(endpoint);
			return { hosts: [{ host: 'a.example', count: 2 }, { host: 'b.example', count: 1, name: 'B' }, { host: 'c.example', count: 1, name: '' }, { host: 1, count: 1 }, null], truncated: true };
		}) as Api);
		expect(await followerHosts()).toEqual({ hosts: [
			{ host: 'a.example', count: 2, name: null },
			{ host: 'b.example', count: 1, name: 'B' },
			{ host: 'c.example', count: 1, name: null },
		], truncated: true });
		expect(calls).toEqual(['plugin/delivery-targets/follower-hosts']);
		expect(followerCounts.value).toEqual(new Map([['a.example', 2], ['b.example', 1], ['c.example', 1]]));
		followerCounts.value = null;
	});

	test('null when the backend does not answer with a list', async () => {
		initApi((async () => ({ hosts: 'x' })) as Api);
		expect(await followerHosts()).toBeNull();
		initApi((async () => null) as Api);
		expect(await followerHosts()).toBeNull();
		initApi((async () => {
			throw new Error('404');
		}) as Api);
		expect(await followerHosts()).toBeNull();
	});

	test('truncated is false unless the backend says so', async () => {
		initApi((async () => ({ hosts: [] })) as Api);
		expect(await followerHosts()).toEqual({ hosts: [], truncated: false });
	});
});

describe('delivery-targets presets', () => {
	test('listPresets reads the list and drops malformed rows', async () => {
		const calls: string[] = [];
		initApi((async (endpoint: string) => {
			calls.push(endpoint);
			return {
				presets: [
					{ id: '1', name: 'A', mode: 'exclude', hosts: ['a.example', 2], selectable: true },
					{ id: '2', name: 'B', mode: 'other', hosts: [], selectable: false },
					{ id: 3, name: 'C', mode: 'include', hosts: [] },
					null,
				],
				limit: 1,
			};
		}) as Api);
		expect(await listPresets()).toEqual({
			presets: [
				{ id: '1', name: 'A', mode: 'exclude', hosts: ['a.example'], selectable: true },
				{ id: '2', name: 'B', mode: 'include', hosts: [], selectable: false },
			],
			limit: 1,
		});
		expect(calls).toEqual(['plugin/delivery-targets/presets/list']);
	});

	test('listPresets is null when the call fails', async () => {
		initApi((async () => { throw new Error('x'); }) as Api);
		expect(await listPresets()).toBeNull();
	});

	test('savePreset sends the choice and tells a reached limit from other failures', async () => {
		const params: unknown[] = [];
		initApi((async (_endpoint: string, p: unknown) => {
			params.push(p);
			return { presets: [], limit: 5 };
		}) as Api);
		expect(await savePreset('A', 'include', ['a.example'])).toEqual({ ok: true, list: { presets: [], limit: 5 } });
		expect(params).toEqual([{ name: 'A', mode: 'include', hosts: ['a.example'] }]);

		initApi((async () => { throw { code: 'PRESET_LIMIT_REACHED' }; }) as Api);
		expect(await savePreset('A', 'include', ['a.example'])).toEqual({ ok: false, reason: 'limit' });
		initApi((async () => { throw new Error('x'); }) as Api);
		expect(await savePreset('A', 'include', ['a.example'])).toEqual({ ok: false, reason: 'failed' });
	});

	test('deletePreset reports success', async () => {
		const params: unknown[] = [];
		initApi((async (_endpoint: string, p: unknown) => { params.push(p); return {}; }) as Api);
		expect(await deletePreset('7')).toBe(true);
		expect(params).toEqual([{ presetId: '7' }]);
		initApi((async () => { throw new Error('x'); }) as Api);
		expect(await deletePreset('7')).toBe(false);
	});
});

describe('delivery-targets noteTargets', () => {
	afterEach(() => {
		_resetNoteTargetsForTest();
		vi.useRealTimers();
	});

	test('asks once for the notes of a timeline and remembers the answers', async () => {
		vi.useFakeTimers();
		const calls: unknown[] = [];
		initApi((async (_endpoint: string, p: { noteIds: string[] }) => {
			calls.push(p.noteIds);
			return {
				n1: { restricted: true, mode: 'include', hosts: [{ host: 'a.example', name: 'A' }, { host: 'b.example', name: null }, null] },
				n2: { restricted: true },
				n3: { restricted: false },
			};
		}) as Api);
		const answers = Promise.all(['n1', 'n2', 'n3', 'n4', 'n1'].map(id => noteTargets(id)));
		await vi.advanceTimersByTimeAsync(NOTE_BATCH_DELAY_MS);
		expect(await answers).toEqual([
			{ mode: 'include', hosts: [{ host: 'a.example', name: 'A' }, { host: 'b.example', name: null }] },
			{},
			null,
			null,
			{ mode: 'include', hosts: [{ host: 'a.example', name: 'A' }, { host: 'b.example', name: null }] },
		]);
		expect(calls).toEqual([['n1', 'n2', 'n3', 'n4']]);
		expect(await noteTargets('n2')).toEqual({});
		expect(calls).toHaveLength(1);
	});

	test('splits a large batch into requests of the backend limit', async () => {
		vi.useFakeTimers();
		const sizes: number[] = [];
		initApi((async (_endpoint: string, p: { noteIds: string[] }) => { sizes.push(p.noteIds.length); return {}; }) as Api);
		const answers = Promise.all(Array.from({ length: MAX_NOTE_IDS + 5 }, (_, i) => noteTargets(`n${i}`)));
		await vi.advanceTimersByTimeAsync(NOTE_BATCH_DELAY_MS);
		await answers;
		expect(sizes).toEqual([MAX_NOTE_IDS, 5]);
	});

	test('keeps at most NOTE_CACHE_LIMIT answers, dropping the least recently used', async () => {
		vi.useFakeTimers();
		const asked: string[][] = [];
		initApi((async (_endpoint: string, p: { noteIds: string[] }) => { asked.push(p.noteIds); return {}; }) as Api);
		const first = Promise.all(Array.from({ length: NOTE_CACHE_LIMIT }, (_, i) => noteTargets(`n${i}`)));
		await vi.advanceTimersByTimeAsync(NOTE_BATCH_DELAY_MS);
		await first;
		asked.length = 0;
		// n0 を使い直してから1件足すと、捨てられるのは次に古い n1。
		await noteTargets('n0');
		const added = noteTargets('extra');
		await vi.advanceTimersByTimeAsync(NOTE_BATCH_DELAY_MS);
		await added;
		const again = Promise.all([noteTargets('n0'), noteTargets('n1')]);
		await vi.advanceTimersByTimeAsync(NOTE_BATCH_DELAY_MS);
		await again;
		expect(asked).toEqual([['extra'], ['n1']]);
	});

	test('asks again after a failed request', async () => {
		vi.useFakeTimers();
		let fail = true;
		initApi((async () => {
			if (fail) throw new Error('x');
			return { n1: { restricted: true } };
		}) as Api);
		const first = noteTargets('n1');
		await vi.advanceTimersByTimeAsync(NOTE_BATCH_DELAY_MS);
		expect(await first).toBeNull();
		fail = false;
		const second = noteTargets('n1');
		await vi.advanceTimersByTimeAsync(NOTE_BATCH_DELAY_MS);
		expect(await second).toEqual({});
	});
});

describe('delivery-targets parentTargets', () => {
	afterEach(() => {
		_resetNoteTargetsForTest();
		vi.useRealTimers();
	});

	test('answers once read, and asks again later only when nothing was read', async () => {
		vi.useFakeTimers();
		let fail = true;
		let calls = 0;
		initApi((async () => {
			calls++;
			if (fail) throw new Error('boom');
			return { p1: { restricted: true } };
		}) as Api);
		const settle = () => vi.advanceTimersByTimeAsync(NOTE_BATCH_DELAY_MS + 1);
		expect(parentTargets('p1')).toBeNull();
		await settle();
		// 読めなかったあと、打つたびに訊き直さない。
		expect(parentTargets('p1')).toBeNull();
		await settle();
		expect(calls).toBe(1);
		fail = false;
		await vi.advanceTimersByTimeAsync(PARENT_RETRY_MS);
		expect(parentTargets('p1')).toBeNull();
		await settle();
		expect(parentTargets('p1')).toEqual({});
		expect(calls).toBe(2);
	});
});
