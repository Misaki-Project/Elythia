/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { expect, test, vi } from 'vitest';
import { createQuotePager, groupRenoters } from './quote-pager.js';
import type { QuotePage } from './quote-pager.js';

type N = { id: string };
const page = (ids: string[], untilId: string, more: boolean): QuotePage<N> => ({ notes: ids.map(id => ({ id })), untilId, more });

// 最初に5件、続きは10件ずつ、前の続きから読む (#102)。
test('the pager reads 5 first, then 10 at a time from where it stopped', async () => {
	const load = vi.fn(async (untilId: string, limit: number) => {
		if (untilId === '') return page(['n9', 'n8'], 'n8', true);
		if (untilId === 'n8') return page(['n7', 'n8'], 'n7', false);
		throw new Error(`unexpected ${untilId}/${limit}`);
	});
	const pager = createQuotePager(load);
	await pager.reset();
	expect(load).toHaveBeenLastCalledWith('', 5);
	expect(pager.items.value?.map(n => n.id)).toEqual(['n9', 'n8']);
	await pager.loadMore();
	expect(load).toHaveBeenLastCalledWith('n8', 10);
	// 同じノートは二度並べない。
	expect(pager.items.value?.map(n => n.id)).toEqual(['n9', 'n8', 'n7']);
	expect(pager.more.value).toBe(false);
	await pager.loadMore();
	expect(load).toHaveBeenCalledTimes(2);

	pager.prepend({ id: 'n10' });
	pager.prepend({ id: 'n9' });
	expect(pager.items.value?.map(n => n.id)).toEqual(['n10', 'n9', 'n8', 'n7']);
});

// 読み直しの途中に届いた古い続きで、新しい一覧を上書きしない。読めなければ空で止める。
test('the pager drops a stale page and offers a retry on failure', async () => {
	let release: (p: QuotePage<N>) => void = () => {};
	const load = vi.fn((untilId: string): Promise<QuotePage<N>> => {
		if (untilId === 'a') return new Promise(resolve => { release = resolve; });
		if (load.mock.calls.length === 1) return Promise.resolve(page(['a'], 'a', true));
		return Promise.resolve(page(['b'], 'b', false));
	});
	const pager = createQuotePager(load);
	await pager.reset();
	const older = pager.loadMore();
	await pager.reset();
	release(page(['old'], 'old', true));
	await older;
	expect(pager.items.value?.map(n => n.id)).toEqual(['b']);
	expect(pager.more.value).toBe(false);

	// 最初の読み込みが落ちたら、本体の一覧と同じく再読み込みを出す (error)。
	let down = true;
	const failing = createQuotePager<N>(async (untilId) => {
		if (down) throw new Error('x');
		return untilId === '' ? page(['n2'], 'n2', true) : page(['n1'], 'n1', false);
	});
	failing.prepend({ id: 'ignored' });
	await failing.reset();
	expect(failing.items.value).toBeNull();
	expect(failing.error.value).toBe(true);
	expect(failing.more.value).toBe(false);
	down = false;
	await failing.reset();
	expect(failing.error.value).toBe(false);
	expect(failing.items.value?.map(n => n.id)).toEqual(['n2']);
	// 続きが落ちたら、「もっと見る」を残して押し直せるようにする。
	down = true;
	await failing.loadMore();
	expect(failing.error.value).toBe(false);
	expect(failing.more.value).toBe(true);
	expect(failing.items.value?.map(n => n.id)).toEqual(['n2']);
	down = false;
	await failing.loadMore();
	expect(failing.items.value?.map(n => n.id)).toEqual(['n2', 'n1']);
});

// 同じ人のリノートは1人にまとめ、回数を数え、代表は一番新しいノートにする。
test('renoters are grouped by user, newest first', () => {
	const got = groupRenoters([
		{ id: 'a1', userId: 'a', createdAt: '2026-12-01T00:00:00Z' },
		{ id: 'b1', userId: 'b', createdAt: '2026-12-02T00:00:00Z' },
		{ id: 'a2', userId: 'a', createdAt: '2026-12-03T00:00:00Z' },
	]);
	expect(got.map(r => [r.note.id, r.count])).toEqual([['a2', 2], ['b1', 1]]);
});
