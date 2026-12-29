/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { countNew, createLiveRefresher, mergeNewest } from './live.js';
import type { XPost } from './api.js';

// 時刻は分で渡す。大きいほど新しい。
function post(id: string, minute: number, repostMinute?: number): XPost {
	const at = (m: number): string => new Date(Date.UTC(2026, 11, 20, 0, m)).toISOString();

	return {
		id, url: '', text: '', createdAt: at(minute), author: { id: '1', name: 'a', screenName: 'a' }, photos: [], hasVideo: false, videos: [],
		counts: { likes: 0, reposts: 0, replies: 0, quotes: 0 }, sensitive: false, state: 'visible',
		...(repostMinute != null ? { entryId: `r${id}`, repostedBy: { xUserId: '2', handle: 'b', name: 'b', at: at(repostMinute) } } : { entryId: id }),
	};
}

const ids = (posts: XPost[]): string[] => posts.map(p => p.entryId ?? p.id);

describe('mergeNewest', () => {
	test('puts new posts where they belong, not only on top', () => {
		const current = [post('5', 50), post('3', 30), post('2', 20), post('1', 10)];
		const page = [post('6', 60), post('5', 50), post('4', 40), post('3', 30)];
		const got = mergeNewest(current, page, true);
		expect(ids(got.posts)).toEqual(['6', '5', '4', '3', '2', '1']);
		expect(got.replaced).toBe(false);
		// 今あるポストは作り直さない。
		expect(got.posts[1]).toBe(current[0]);
		expect(countNew(current, page)).toBe(2);
	});

	test('drops posts that the page no longer has, but only inside its range', () => {
		const got = mergeNewest([post('5', 50), post('4', 40), post('2', 20)], [post('6', 60), post('5', 50), post('3', 30)], true);
		expect(ids(got.posts)).toEqual(['6', '5', '3', '2']);
	});

	test('uses the time of the repost', () => {
		// 元のポストは古いが、リポストした時刻は page の範囲の中。page に無いので落とす。
		const got = mergeNewest([post('5', 50), post('1', 1, 45), post('2', 20)], [post('5', 50), post('4', 40)], true);
		expect(ids(got.posts)).toEqual(['5', '4', '2']);
	});

	test('starts over when nothing overlaps', () => {
		const got = mergeNewest([post('2', 20), post('1', 10)], [post('9', 90), post('8', 80)], true);
		expect(ids(got.posts)).toEqual(['9', '8']);
		expect(got.replaced).toBe(true);
	});

	test('takes the page as it is when there is nothing after it', () => {
		const got = mergeNewest([post('2', 20), post('1', 10)], [post('3', 30), post('2', 20)], false);
		expect(ids(got.posts)).toEqual(['3', '2']);
		expect(got.replaced).toBe(true);
	});
});

describe('createLiveRefresher', () => {
	beforeEach(() => { vi.useFakeTimers(); });
	afterEach(() => { vi.useRealTimers(); });

	test('reads once for updates in a row, and keeps a gap', async () => {
		const refresh = vi.fn(async () => {});
		const live = createLiveRefresher(refresh, () => false, () => 0);
		live.notify();
		live.notify();
		await vi.advanceTimersByTimeAsync(999);
		expect(refresh).toHaveBeenCalledTimes(0);
		live.notify();
		await vi.advanceTimersByTimeAsync(1);
		expect(refresh).toHaveBeenCalledTimes(1);
		live.notify();
		await vi.advanceTimersByTimeAsync(9999);
		expect(refresh).toHaveBeenCalledTimes(1);
		await vi.advanceTimersByTimeAsync(1);
		expect(refresh).toHaveBeenCalledTimes(2);
		// 知らせが無ければ読まない。
		await vi.advanceTimersByTimeAsync(60 * 1000);
		expect(refresh).toHaveBeenCalledTimes(2);
	});

	test('does not miss an update that arrives while reading', async () => {
		let finish = (): void => {};
		const refresh = vi.fn(() => new Promise<void>(resolve => { finish = resolve; }));
		const live = createLiveRefresher(refresh, () => false, () => 0);
		live.notify();
		await vi.advanceTimersByTimeAsync(1000);
		live.notify();
		await vi.advanceTimersByTimeAsync(60 * 1000);
		expect(refresh).toHaveBeenCalledTimes(1);
		finish();
		await vi.advanceTimersByTimeAsync(10 * 1000);
		expect(refresh).toHaveBeenCalledTimes(2);
	});

	test('waits until the screen is in sight', async () => {
		let hidden = true;
		const refresh = vi.fn(async () => {});
		const live = createLiveRefresher(refresh, () => hidden, () => 0);
		live.notify();
		live.notify();
		await vi.advanceTimersByTimeAsync(60 * 1000);
		expect(refresh).toHaveBeenCalledTimes(0);
		hidden = false;
		live.shown();
		await vi.advanceTimersByTimeAsync(1000);
		expect(refresh).toHaveBeenCalledTimes(1);
		// 隠れているあいだに知らせが無ければ、戻っても読まない。
		live.shown();
		await vi.advanceTimersByTimeAsync(60 * 1000);
		expect(refresh).toHaveBeenCalledTimes(1);
	});

	test('stops when disposed', async () => {
		const refresh = vi.fn(async () => {});
		const live = createLiveRefresher(refresh, () => false, () => 0);
		live.notify();
		live.dispose();
		live.notify();
		await vi.advanceTimersByTimeAsync(60 * 1000);
		expect(refresh).toHaveBeenCalledTimes(0);
	});
});
