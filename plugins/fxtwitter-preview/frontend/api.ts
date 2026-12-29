/*
 * SPDX-FileCopyrightText: syuilo and misskey-project
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { ref } from 'vue';
import type { PluginHost, PluginMediaItem } from '@/plugin-api.js';

export const apiSession = ref(0);

let call: PluginHost['api'];
let rawFetch: PluginHost['fetch'];
let showMedia: PluginHost['openMedia'] = async () => undefined;

export function initApi(
	fn: PluginHost['api'],
	fetcher: PluginHost['fetch'] = (path, options) => window.fetch(path, options),
	mediaViewer: PluginHost['openMedia'] = async () => undefined,
): void {
	apiSession.value++;
	call = fn;
	rawFetch = fetcher;
	showMedia = mediaViewer;
}

export function openPluginMedia(...args: Parameters<PluginHost['openMedia']>): ReturnType<PluginHost['openMedia']> {
	return showMedia(...args);
}

function graphemes(value: string): string[] {
	if (typeof Intl.Segmenter === 'function') {
		return Array.from(new Intl.Segmenter(undefined, { granularity: 'grapheme' }).segment(value), part => part.segment);
	}
	return Array.from(value);
}

export function truncatePostText(value: string): { text: string; truncated: boolean } {
	const segmented = graphemes(value);
	const lines = value.split('\n');
	if (segmented.length < 140 && lines.length < 6) return { text: value, truncated: false };

	let text = lines.length >= 6 ? lines.slice(0, 5).join('\n') : value;
	const visible = graphemes(text);
	if (visible.length >= 140) text = visible.slice(0, 139).join('');
	return { text, truncated: true };
}

export function api<T>(path: string, params: Record<string, unknown> = {}, options?: { signal?: AbortSignal }): Promise<T> {
	return call<T>(`plugin/fxtwitter-preview/${path}`, params, options);
}

export function nativeApi<T>(endpoint: string, params: Record<string, unknown> = {}): Promise<T> {
	return call<T>(endpoint, params);
}

export function fetchPluginResource(path: string, options?: RequestInit): Promise<Response> {
	return rawFetch(path, options);
}

export type Capabilities = {
	externalFetchEnabled: boolean;
	refetchIntervalSeconds: number;
	videoPlaybackMode: 'officialEmbed' | 'linkOnly' | 'nativeProxy';
	mediaMode: 'sameOriginProxy';
};

export type PublicVideo = {
	// youtube は officialEmbed のときだけ来る。providerVideoId が動画の ID (#89)。
	provider: 'x' | 'external' | 'youtube';
	providerVideoId?: string;
	mediaIdentity?: string;
	posterUrl?: string;
	posterExpiresAt?: string;
	durationMs?: number;
	playbackAvailable?: boolean;
	playbackUrl?: string;
	embedToken?: string;
	embedExpiresAt?: string;
};

/**
 * Where FxVideoPreview reads the poster and the video outside a note's card
 * (#95)。x-mirror は自分の中継のルートから読む。video は再生用の URL を返し
 * (本体のビューアがその URL を Range で読む。#155)、無ければ再生できない。
 */
export type FxVideoSource = {
	poster?: (signal: AbortSignal) => Promise<Blob | null>;
	video?: (signal: AbortSignal) => Promise<string>;
	openViewer: (item: PluginMediaItem) => Promise<void>;
};

export type PublicPost = {
	quoteUnavailableReason?: UnavailableReason;
	id: string;
	url: string;
	text: string;
	// X が付けた本文の言語 (分かれば)。カードの「翻訳」を出すかに使う。
	lang?: string;
	// Xのコミュニティノート (#145)。
	communityNote?: { text: string; entities?: PublicTextEntity[] };
	createdAt?: string;
	author: { name: string; screenName: string; avatarUrl?: string; profileUrl?: string };
	textEntities?: PublicTextEntity[];
	likes: number;
	reposts: number;
	quotes: number;
	replies: number;
	images: Array<{ url: string; width?: number; height?: number; alt?: string }>;
	hasVideo: boolean;
	isSensitive?: boolean;
	videos?: PublicVideo[];
	video?: PublicVideo;
	quote?: PublicQuotedPost;
};

export type PublicQuotedPost = {
	id: string;
	url: string;
	text: string;
	createdAt?: string;
	author: { name: string; screenName: string; avatarUrl?: string; profileUrl?: string };
	textEntities?: PublicTextEntity[];
	images: Array<{ url: string; width?: number; height?: number; alt?: string }>;
	hasVideo: boolean;
	isSensitive?: boolean;
	videos?: PublicVideo[];
	video?: PublicVideo;
};

export type PublicTextEntity = {
	kind: 'url' | 'hashtag' | 'mention';
	start: number;
	end: number;
	display: string;
	href?: string;
	tag?: string;
};

export type PreviewResponse = {
	unavailableReason?: UnavailableReason;
	state: 'pending' | 'ready' | 'stale' | 'unavailable' | 'disabled';
	error?: 'invalid-response';
	postId?: string;
	post?: PublicPost;
	fetchedAt?: string;
	nextPollAt?: string;
	stale?: boolean;
};

export type AuditSnapshot = {
	bodyFormat: 'normalized_text_v1';
	id: number;
	postId: string;
	body: string;
	contentHash: string;
	observedAt: string;
};

export type UnavailableReason = 'deleted' | 'suspended' | 'private' | 'blocked' | 'unavailable' | 'unknown' | 'fetch_failed' | 'protected';

export function unavailableMessage(reason?: UnavailableReason): string {
	switch (reason) {
		case 'deleted': return 'この投稿は削除されています。';
		case 'suspended': return '投稿者のアカウントは凍結されています。';
		case 'private': return 'この投稿は非公開です。';
		case 'blocked': return 'この投稿へのアクセスはブロックされています。';
		case 'unavailable': return 'この投稿は利用できません。';
		// 鍵アカウントになった人のポストは、モデレーター以外に出さない (#159)。
		case 'protected': return '鍵アカウントのため表示していません。';
		case 'fetch_failed': return '投稿の取得に失敗しました。';
		default: return '投稿の状態を確認できませんでした。';
	}
}

/** The current hour's fetch counts (admin/status). lent は借り手ごとの貸した数。 */
export type FetchUsage = {
	hourStart: string;
	globalUsed: number;
	globalPerHour: number;
	reservePerHour: number;
	lent: Record<string, number>;
	pause?: { until: string; reportedBy: string };
};

export type RateLimitSettings = {
	revision: number;
	globalPerHour: number;
	updatedAt: string;
	updatedBy?: string;
};

// 本文が言語を持たないと X が決めたもの (メディアだけ、ハッシュタグだけなど)。訳さない。
const noLanguage = new Set(['zxx', 'qme', 'qht', 'qam', 'qct']);

/**
 * Whether a post is in another language than targetLang, so the translate
 * translate item is shown in the menu. X の言語 (lang) で決め、分からないとき (前の版で保存した、
 * und、qst) は本文から決める: 訳す先が日本語なら、仮名を含む本文は日本語とみなす。
 */
export function needsTranslation(post: { text: string; lang?: string }, targetLang: string): boolean {
	const text = post.text.replace(/https?:\/\/\S+/g, '');
	if (!/\p{L}/u.test(text)) return false;
	const target = targetLang.split('-')[0].toLowerCase();
	const lang = (post.lang ?? '').split('-')[0].toLowerCase();
	if (noLanguage.has(lang)) return false;
	if (lang !== '' && lang !== 'und' && lang !== 'qst') return lang !== target;
	if (target === 'ja') return !/[\u3040-\u30ff]/.test(text);
	return true;
}
