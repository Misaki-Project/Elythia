/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { nativeApi } from './api.js';

export type XMirrorLinks = { post: boolean; profile: boolean };

let cached: Promise<XMirrorLinks> | null = null;

/**
 * Whether the viewer can open X posts and profiles in x-mirror (#96).
 *
 * x-mirror が有効で、ロールのポリシーで見られるときだけ、カードからx-mirrorの画面へ
 * つなぐ。x-mirror が無い・無効・聞けないときは、今までどおりXへのリンクにする。
 * 答えはページを開いている間使い回す (失敗したら次に聞き直す)。
 */
export function xMirrorLinks(): Promise<XMirrorLinks> {
	cached ??= nativeApi<{ policy?: { post?: boolean; profile?: boolean } }>('plugin/x-mirror/me')
		.then(res => ({ post: res.policy?.post === true, profile: res.policy?.profile === true }))
		.catch(() => {
			cached = null;
			return { post: false, profile: false };
		});
	return cached;
}

export function _resetXMirrorLinksForTest(): void {
	cached = null;
}

export function xMirrorPostPath(id: string): string {
	return `/plugin/x-mirror/post/${encodeURIComponent(id)}`;
}

export function xMirrorProfilePath(handle: string): string {
	return `/plugin/x-mirror/user/${encodeURIComponent(handle)}`;
}

/** The local reactions of an X post in x-mirror (#145)。 */
export type XMirrorReactions = { counts: Record<string, number>; mine?: string };

// カードは画面に並ぶ分だけ同時に聞くので、同じ順番の中で聞いたものを1回にまとめる。
const summaryBatchMax = 50;
let pending: Map<string, ((r: XMirrorReactions | null) => void)[]> | null = null;

async function flushSummary(batch: Map<string, ((r: XMirrorReactions | null) => void)[]>): Promise<void> {
	const ids = [...batch.keys()];
	for (let i = 0; i < ids.length; i += summaryBatchMax) {
		const chunk = ids.slice(i, i + summaryBatchMax);
		let posts: Record<string, XMirrorReactions> = {};
		try {
			posts = (await nativeApi<{ posts?: Record<string, XMirrorReactions> }>('plugin/x-mirror/reactions/summary', { postIds: chunk })).posts ?? {};
		} catch {
			// x-mirror が無い・使えない・失敗したときは、リアクションを出さない (カードは単体で動く)。
			posts = {};
		}
		for (const id of chunk) {
			for (const resolve of batch.get(id) ?? []) resolve(posts[id] ?? null);
		}
	}
}

/**
 * The x-mirror reactions of a post, or null when x-mirror has none to show.
 *
 * x-mirror でポストを見られるとき (xMirrorLinks().post) だけ聞く。見られない・
 * x-mirror が無いときは、聞かずに null を返す (エラーは出さない)。
 */
export async function xMirrorReactions(postId: string): Promise<XMirrorReactions | null> {
	if (!(await xMirrorLinks()).post) return null;
	return new Promise(resolve => {
		if (pending == null) {
			pending = new Map();
			const batch = pending;
			queueMicrotask(() => {
				pending = null;
				void flushSummary(batch);
			});
		}
		pending.set(postId, [...(pending.get(postId) ?? []), resolve]);
	});
}

/** Reacts to a post in x-mirror (null takes the reaction back)。 */
export async function setXMirrorReaction(postId: string, reaction: string | null): Promise<void> {
	if (reaction == null) {
		await nativeApi('plugin/x-mirror/unreact', { postId });
	} else {
		await nativeApi('plugin/x-mirror/react', { postId, reaction });
	}
}

/** Who reacted to a post in x-mirror (本体のリアクションの一覧で使う)。 */
export function xMirrorReactionUsers(postId: string, reaction: string): Promise<{ userId: string }[]> {
	return nativeApi<{ userId: string }[]>('plugin/x-mirror/reactions', { postId, reaction, limit: 10 });
}
