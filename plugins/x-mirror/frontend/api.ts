/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import type { PluginHost } from '@/plugin-api.js';
import type { PublicTextEntity } from '../../fxtwitter-preview/frontend/api.js';

export type XAuthor = { id: string; name: string; screenName: string; avatarUrl?: string };
export type XPhoto = { url: string; thumbUrl?: string; width?: number; height?: number; alt?: string };
export type LocalReactions = { counts: Record<string, number>; mine?: string; quotes: number };

export type XVideo = {
	thumb?: string;
	durationMs?: number;
	available: boolean;
};

export type XPost = {
	id: string;
	url: string;
	text: string;
	// X が付けた本文の言語 (ja、en など)。前の版で保存したポストには無い。
	lang?: string;
	// 本文のリンク(fxtwitter-preview と同じ形)。ハッシュタグは本体のハッシュタグへつなぐ。
	textEntities?: PublicTextEntity[];
	createdAt: string;
	author: XAuthor;
	photos: XPhoto[];
	hasVideo: boolean;
	// 動画は fxtwitter-preview と同じく複数ある。中継できるか、と長さ (#95)。
	// 中継先の URL は来ない。
	videos: XVideo[];
	replyToId?: string;
	replyToHandle?: string;
	quoteId?: string;
	counts: { likes: number; reposts: number; replies: number; quotes: number };
	// Xのコミュニティノート (FxTwitter から取れたときだけ。#145)。
	communityNote?: { text: string; entities?: PublicTextEntity[] };
	sensitive: boolean;
	state: 'visible' | 'deleted' | 'hidden';
	// 隠した理由 (#158)。moderator はモデレーターの非表示、block は取得の停止、
	// protected は鍵アカウント。表示中なら無い。
	hiddenReason?: 'moderator' | 'block' | 'protected';
	quote?: XPost;
	reactions?: LocalReactions;
	// 一覧でだけ付く。entryId は一覧の中で一意な値で、続きを読むときに渡す
	// (リポストは元のポストと別の値になる)。
	entryId?: string;
	// 詳細でだけ付く。取得を止めたときに中身を消したポスト (モデレーターに見える)。
	contentPurged?: boolean;
	repostedBy?: { xUserId: string; handle: string; name: string; at?: string; avatarUrl?: string };
	// 保存済みの返信元(タイムラインと一覧だけ)。
	replyTo?: XPost;
};

// FxTwitter から取れた項目だけが入る。固定ポストと関連アカウントは取れないので無い。
export type XProfile = {
	id: string;
	name: string;
	screenName: string;
	avatarUrl?: string;
	bannerUrl?: string;
	description: string;
	location?: string; // eslint-disable-line id-denylist -- APIの項目名(所在地)で、window.location ではない
	website?: { url: string; display: string };
	protected: boolean;
	followers: number;
	following: number;
	statuses: number;
	mediaCount: number;
	likes: number;
	joinedAt?: string;
	birthday?: { day?: number; month?: number; year?: number };
	verification?: { verified: boolean; type?: Exclude<Badge, 'none'>; verifiedAt?: string };
	about?: { basedIn?: string; locationAccurate?: boolean; source?: string; usernameChanges?: number; lastRenamedAt?: string };
};

export type Subscription = { xUserId: string; handle: string; status: 'pending' | 'approved' | 'rejected'; displayName?: string; avatarUrl?: string; lastPolledAt?: string; fetchFailing?: boolean };

export type Tier = { minOnline: number; minActive: number; intervalMinutes: number };
export type Badge = 'government' | 'organization' | 'individual' | 'none';
// アカウントごとの、「すべて」のタイムラインへの出し方。default はバッジの条件どおり。
export type AllTimeline = 'default' | 'always' | 'never';
export type Settings = {
	mode: 'approval' | 'open';
	maxAccounts: number;
	onlineWindowMinutes: number;
	activeWindowHours: number;
	tiers: Tier[];
	// 1時間あたりの取得の上限。null なら設定ファイルの値 (configDefaults) を使う。
	feedPerHour: number | null;
	treePerHour: number | null;
	// 「すべて」のタイムラインに出す、認証バッジの種類 (#169)。
	allTimelineBadges: Badge[];
	configDefaults?: { feedPerHour: number; treePerHour: number };
	updatedAt?: string;
	updatedBy?: string;
};

let rawFetch: PluginHost['fetch'] | null = null;
let openMediaImpl: PluginHost['openMedia'] | null = null;
let coreApi: PluginHost['api'] | null = null;
let hostEvents: PluginHost['events'] | null = null;

export function initApi(host: Pick<PluginHost, 'fetch' | 'openMedia' | 'api' | 'events'>): void {
	rawFetch = host.fetch;
	coreApi = host.api;
	hostEvents = host.events;
	openMediaImpl = host.openMedia;
}

export async function fetchMediaBlob(path: string, signal?: AbortSignal): Promise<Blob | null> {
	if (rawFetch == null) return null;
	try {
		const res = await rawFetch(path, { signal });
		return res.ok ? await res.blob() : null;
	} catch {
		return null;
	}
}

export function openMedia(...args: Parameters<PluginHost['openMedia']>): Promise<void> {
	return openMediaImpl?.(...args) ?? Promise.resolve();
}

export class XMirrorApiError extends Error {
	constructor(readonly status: number, readonly code: string, message: string) {
		super(message);
	}
}

// host.api は本文にセッションのトークン(i)を入れるが、x-mirror のルートは知らない
// 項目を拒む(BindStrict)。fxtwitter-preview と同じく host.fetch で送り、
// トークンはヘッダーで渡す。
export async function api<T>(endpoint: string, params: Record<string, unknown> = {}, signal?: AbortSignal): Promise<T> {
	if (rawFetch == null) throw new Error('x-mirror api is not initialized');
	const res = await rawFetch(`/api/plugin/x-mirror/${endpoint}`, {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(params),
		signal,
	});
	if (res.status === 204) return undefined as T;
	const body = await res.json().catch(() => null) as { error?: { code?: string; message?: string } } | null;
	if (!res.ok) {
		throw new XMirrorApiError(res.status, body?.error?.code ?? '', body?.error?.message ?? `status ${res.status}`);
	}
	return body as T;
}

// startVideo starts the playback of a relayed video and returns the URL the
// host's viewer reads with Range (#155)。失敗は投げる (画面は理由か再試行を出す)。
// 署名の確かめは本体が行う。ここでは別の動画の URL を開かないことだけを見る。
export async function startVideo(postId: string, index: number, signal: AbortSignal): Promise<string> {
	const { url } = await api<{ url: string }>('video/stream', { postId, index }, signal);
	const parsed = new URL(url, window.location.origin);
	if (parsed.origin !== window.location.origin || parsed.hash !== '' || parsed.pathname !== '/api/plugin/x-mirror/video/range'
		|| parsed.searchParams.get('postId') !== postId || parsed.searchParams.get('index') !== String(index)) throw new Error('invalid playback URL');
	return url;
}

// 画像は認証付きで取り、Blob のURLにして渡す(セッションはCookieではないため)。
export async function fetchMediaURL(path: string, signal?: AbortSignal): Promise<string | null> {
	if (rawFetch == null) return null;
	try {
		const res = await rawFetch(path, { signal });
		if (!res.ok) return null;
		return URL.createObjectURL(await res.blob());
	} catch {
		return null;
	}
}

// サーバーが新しいポストを保存したら呼ぶ (#168)。戻り値は聞くのをやめる関数。
export function onTimelineUpdated(listener: () => void): () => void {
	return hostEvents?.on('timeline', listener) ?? (() => {});
}

// リアルタイムモードを切っている人には知らせが届かない。
export function timelineEventsAvailable(): boolean {
	return hostEvents?.available === true;
}

const countFormatter = new Intl.NumberFormat();

// X上の数を、概数にせず桁区切りで出す(fxtwitter-preview のカードと同じ。#94)。
export function formatCount(n: number): string {
	return countFormatter.format(Math.max(0, n));
}

export type Policy = { timeline: boolean; post: boolean; profile: boolean; subscribe: boolean; subscriptionLimit: number };
export type Block = { xUserId?: string; handle: string; reason: string; blockedBy: string; blockedAt: string };
// videoPlaybackMode は fxtwitter-preview の設定 (#95)。nativeProxy のときだけその場で再生する。
export type Viewer = { moderator: boolean; policy: Policy; videoPlaybackMode?: 'nativeProxy' | 'officialEmbed' | 'linkOnly' };

// 閲覧者の情報(モデレーターか・ロールで何が使えるか)は、画面ごとに取り直さず1回だけ読む。
// 失敗したときは次に呼ばれたときに読み直す。
let viewerPromise: Promise<Viewer | null> | null = null;
export function viewer(): Promise<Viewer | null> {
	viewerPromise ??= api<Viewer>('me').catch(() => {
		viewerPromise = null;
		return null;
	});
	return viewerPromise;
}

// ロールのポリシーで断られたか(画面は「このロールでは使えません」と出す)。
export function deniedByRole(err: unknown): boolean {
	return err instanceof XMirrorApiError && err.code === 'NOT_ALLOWED_BY_ROLE';
}

export function profilePath(handle: string): string {
	return `/plugin/x-mirror/user/${encodeURIComponent(handle)}`;
}

// 本文と自己紹介のURLだけをリンクにする(Xの本文は本体の MFM として読まない)。
const urlPattern = /(https?:\/\/[^\s]+)/g;
export function linkParts(text: string): { text: string; href: string | null }[] {
	return text.split(urlPattern).filter(p => p !== '').map(p => (/^https?:\/\//.test(p) ? { text: p.replace(/^https?:\/\//, ''), href: p } : { text: p, href: null }));
}

export function postPath(id: string): string {
	return `/plugin/x-mirror/post/${id}`;
}

// 本体の API(notes/show など)。こちらは本文に i を入れる従来の呼び方でよい。
export function callCore<T>(endpoint: string, params: Record<string, unknown> = {}): Promise<T> {
	if (coreApi == null) throw new Error('x-mirror api is not initialized');
	return coreApi<T>(endpoint, params);
}

const urlInText = /https?:\/\/[^\s<>"'()（）「」]+/g;
const trailingProse = /[.,!?;:。、！？；：…)）\]】』」]+$/;
const statusUrl = /^https?:\/\/(?:(?:www|mobile)\.)?(?:x|twitter)\.com\/(?:[A-Za-z0-9_]{1,15}|i(?:\/web)?)\/status(?:es)?\/([0-9]{1,20})(?:[/?#].*)?$/;

/**
 * The X posts a note body links to, each once, in order. サーバーの notes.go と
 * 同じ見つけ方 (文末の句読点は外す)。投稿したノートが、どのポストへの反応として
 * 記録されるかを画面で先に決めるのに使う。
 */
export function linkedPostIds(text: string): string[] {
	const out: string[] = [];
	for (const m of text.matchAll(urlInText)) {
		const id = statusUrl.exec(m[0].replace(trailingProse, ''))?.[1];
		if (id != null && !out.includes(id)) out.push(id);
	}
	return out;
}

/**
 * Whether the server records a note as a renote (本文がXのポストへのリンク1つだけ) or
 * a quote. サーバーの notes.go と同じ決め方で、リンクの後ろの句読点は本文に残る。
 */
export function linkKind(text: string): 'renote' | 'quote' {
	let rest = '';
	let last = 0;
	let links = 0;
	for (const m of text.matchAll(urlInText)) {
		const url = m[0].replace(trailingProse, '');
		if (statusUrl.exec(url) == null) continue;
		rest += text.slice(last, m.index);
		last = m.index + url.length;
		links++;
	}
	rest += text.slice(last);
	return links === 1 && rest.trim() === '' ? 'renote' : 'quote';
}

// Xのポストのリノートの公開範囲 (#93)。宛先を指定する形は選べない(宛先が無い)ので、
// 一番狭いフォロワー限定にする。ほかは本体のリノートの決め方のまま。
export function xRenoteVisibility(v: 'public' | 'home' | 'followers' | 'specified'): 'public' | 'home' | 'followers' {
	return v === 'specified' ? 'followers' : v;
}

// 訳すかどうかの決め方は、fxtwitter-preview のカードと同じものを使う (#145)。
export { needsTranslation } from '../../fxtwitter-preview/frontend/api.js';
