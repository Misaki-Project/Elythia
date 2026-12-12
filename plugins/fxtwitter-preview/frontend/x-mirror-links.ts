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
