/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import type { XPost } from './api.js';

// タイムラインを開いたまま、新しいポストを足す仕組み (#168)。

const keyOf = (p: XPost): string => p.entryId ?? p.id;
// 一覧の並びの時刻。リポストはリポストした時刻 (サーバーの Timeline と同じ)。
const timeOf = (p: XPost): number => Date.parse(p.repostedBy?.at ?? p.createdAt);

/** How many entries of the newest page are not in the list yet. */
export function countNew(current: XPost[], page: XPost[]): number {
	const known = new Set(current.map(keyOf));
	return page.filter(p => !known.has(keyOf(p))).length;
}

/**
 * Puts the newest page into the list.
 *
 * 巡回はアカウントごとに間隔が違うので、後から届いたポストが一覧の途中に入ることが
 * ある。上に足すだけでは抜けるので、page の範囲は page の並びに合わせ、それより古い
 * 分は今の一覧を残す。範囲の中で page に無いもの (隠した・消えた) は落とす。
 * 今あるポストは同じオブジェクトのまま残し、開いている表示を作り直さない。
 *
 * full は、page の先にまだポストがあるか。page が今の一覧と1つも重ならないときは、
 * 間に取っていないポストがありうるので、今の一覧を捨てて page から始める
 * (replaced が true。続きは page の最後から読む)。
 */
export function mergeNewest(current: XPost[], page: XPost[], full: boolean): { posts: XPost[]; replaced: boolean } {
	const byKey = new Map(current.map(p => [keyOf(p), p]));
	const head = page.map(p => byKey.get(keyOf(p)) ?? p);
	if (!full || current.length === 0) return { posts: head, replaced: true };
	if (!page.some(p => byKey.has(keyOf(p)))) return { posts: head, replaced: true };
	const inPage = new Set(page.map(keyOf));
	const oldest = timeOf(page[page.length - 1]);
	return { posts: [...head, ...current.filter(p => !inPage.has(keyOf(p)) && timeOf(p) <= oldest)], replaced: false };
}

// 知らせを受けてから読むまでの時間。続けて届いた知らせを1回にまとめ、開いている人が
// 一斉に読みに来ないよう、人によってずらす。
const delayMs = 1000;
const jitterMs = 2000;
// 続けて読むときに空ける時間。
const minGapMs = 10 * 1000;

/**
 * Calls refresh for the updates it is told about, not more often than needed.
 * 画面が見えていないあいだは読まずに覚えておき、見えたときに1回だけ読む。
 */
export function createLiveRefresher(refresh: () => Promise<void>, hidden: () => boolean, random: () => number = Math.random): {
	notify: () => void;
	/** Tell it that the screen came back in sight. */
	shown: () => void;
	dispose: () => void;
} {
	let timer: number | null = null;
	let pending = false; // 読んでいる途中か、見えていないあいだに知らせがあった
	let running = false;
	let disposed = false;
	let lastRun = -Infinity;

	function notify(): void {
		if (disposed) return;
		if (running || hidden()) {
			pending = true;
			return;
		}
		if (timer != null) return;
		const wait = Math.max(delayMs + random() * jitterMs, lastRun + minGapMs - Date.now());
		timer = window.setTimeout(() => { void run(); }, wait);
	}

	async function run(): Promise<void> {
		timer = null;
		if (hidden()) {
			pending = true;
			return;
		}
		pending = false;
		running = true;
		lastRun = Date.now();
		try {
			await refresh();
		} finally {
			running = false;
			if (pending) notify();
		}
	}

	return {
		notify,
		shown: () => { if (pending) notify(); },
		dispose: () => {
			disposed = true;
			if (timer != null) window.clearTimeout(timer);
		},
	};
}
