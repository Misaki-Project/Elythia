/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { shallowReactive, shallowRef } from 'vue';

type Api = <T>(endpoint: string, params?: Record<string, unknown>, options?: { signal?: AbortSignal }) => Promise<T>;

let call: Api | null = null;

/** Called once from the plugin's setup. */
export function initApi(fn: Api): void {
	call = fn;
}

/** How long to wait for the backend before leaving the button out. */
export const AVAILABLE_TIMEOUT_MS = 5000;

/**
 * Reports whether this plugin's backend is running on the server.
 *
 * 運営者が設定でバックエンドを止めても、frontend はビルドに含まれたまま読み込ま
 * れる。止まっていればルートも無いので、答えが返らなければボタンを出さない。
 * 起動を待たせ続けないよう、時間を区切る。未ログインでも失敗するが、投稿できない
 * のでボタンは要らない。
 */
export async function isAvailable(api: Api, timeoutMs = AVAILABLE_TIMEOUT_MS): Promise<boolean> {
	try {
		const res = await api<{ available?: unknown }>('plugin/delivery-targets/available', {}, { signal: AbortSignal.timeout(timeoutMs) });
		return res?.available === true;
	} catch {
		return false;
	}
}

type Instance = { host: string; name?: string | null };

/** Up to how many known servers one search shows. */
export const SEARCH_LIMIT = 10;

/**
 * Searches the known servers whose host contains query, for servers not among
 * the followers'. 便利のためのもので、失敗しても選ぶのは続けられるので、
 * エラーは空の結果にする。
 */
export async function searchServers(query: string, signal?: AbortSignal): Promise<{ host: string; name: string | null }[]> {
	if (call == null || query.trim() === '') return [];
	try {
		// 応答しない・配信を止めた・ブロック中のサーバーは、選んでも届かないので出さない。
		const res = await call<Instance[]>('federation/instances', {
			host: query.trim(),
			limit: SEARCH_LIMIT,
			sort: '+pubSub',
			notResponding: false,
			suspended: false,
			blocked: false,
		}, { signal });
		return res.map(i => ({ host: i.host, name: typeof i.name === 'string' && i.name !== '' ? i.name : null }));
	} catch {
		return [];
	}
}

export type FollowerHost = { host: string; count: number; name: string | null };
export type FollowerHosts = { hosts: FollowerHost[]; truncated: boolean };

/**
 * The follower count per server, from the last list read. 指定の要約 (投稿フォームと
 * ダイアログ) が人数を出すために使う。読む前は null。反応する値なので、一覧が
 * 届いたら要約も書き直される。
 */
export const followerCounts = shallowRef<ReadonlyMap<string, number> | null>(null);

/**
 * Lists the remote servers where the signed-in user has followers, most
 * followers first. 応答しないサーバーなどはバックエンドが外している。
 * 読めなければ null (一覧を出さず、入力で選べば足りる)。
 */
export async function followerHosts(signal?: AbortSignal): Promise<FollowerHosts | null> {
	if (call == null) return null;
	try {
		const res = await call<Partial<FollowerHosts> | null>('plugin/delivery-targets/follower-hosts', {}, { signal });
		if (res == null || !Array.isArray(res.hosts)) return null;
		const list = {
			hosts: res.hosts
				.filter(h => typeof h?.host === 'string' && typeof h.count === 'number')
				.map(h => ({ host: h.host, count: h.count, name: typeof h.name === 'string' && h.name !== '' ? h.name : null })),
			truncated: res.truncated === true,
		};
		followerCounts.value = new Map(list.hosts.map(h => [h.host, h.count]));
		return list;
	} catch {
		return null;
	}
}

export type Preset = {
	id: string;
	name: string;
	mode: 'include' | 'exclude';
	hosts: string[];
	/** False for presets beyond the current limit (newest ones). 消すことはできる。 */
	selectable: boolean;
};
export type PresetList = { presets: Preset[]; limit: number };

function toPresetList(res: unknown): PresetList {
	const v = (res ?? {}) as Partial<{ presets: unknown; limit: unknown }>;
	const presets = Array.isArray(v.presets) ? v.presets : [];
	return {
		presets: presets.flatMap((p: Partial<Preset> | null) => {
			if (p == null || typeof p.id !== 'string' || typeof p.name !== 'string' || !Array.isArray(p.hosts)) return [];
			return [{
				id: p.id,
				name: p.name,
				mode: p.mode === 'exclude' ? 'exclude' : 'include',
				hosts: p.hosts.filter((h): h is string => typeof h === 'string'),
				selectable: p.selectable === true,
			}];
		}),
		limit: typeof v.limit === 'number' ? v.limit : 0,
	};
}

/** Lists the signed-in user's presets, oldest first. 読めなければ null。 */
export async function listPresets(signal?: AbortSignal): Promise<PresetList | null> {
	if (call == null) return null;
	try {
		return toPresetList(await call('plugin/delivery-targets/presets/list', {}, { signal }));
	} catch {
		return null;
	}
}

/** The outcome of saving a preset. */
export type SaveResult = { ok: true; list: PresetList } | { ok: false; reason: 'limit' | 'failed' };

/** Saves a preset under name. 同じ名前があれば置き換える。 */
export async function savePreset(name: string, mode: 'include' | 'exclude', hosts: string[]): Promise<SaveResult> {
	if (call == null) return { ok: false, reason: 'failed' };
	try {
		return { ok: true, list: toPresetList(await call('plugin/delivery-targets/presets/create', { name, mode, hosts })) };
	} catch (err) {
		const code = (err as { code?: unknown } | null)?.code;
		return { ok: false, reason: code === 'PRESET_LIMIT_REACHED' ? 'limit' : 'failed' };
	}
}

/** Deletes one of the signed-in user's presets. */
export async function deletePreset(presetId: string): Promise<boolean> {
	if (call == null) return false;
	try {
		await call('plugin/delivery-targets/presets/delete', { presetId });
		return true;
	} catch {
		return false;
	}
}

export type TargetHost = { host: string; name: string | null };
/**
 * What the backend tells about a narrowed note. mode と hosts は、作者本人と
 * モデレーター以上にだけ入る。
 */
export type NoteTargets = {
	mode?: 'include' | 'exclude';
	hosts?: TargetHost[];
	/** True when the signed-in user wrote the note. */
	own?: boolean;
	/**
	 * What the note inherited from the notes it replies to or quotes (#161)。
	 * 他人の絞りを引き継いでいて中身を見せられないときは、mode が無い。
	 */
	inherited?: { mode?: 'include' | 'exclude'; hosts: TargetHost[] };
};

/** Up to how many notes one request asks about (the backend's MaxNoteIDs). */
export const MAX_NOTE_IDS = 100;
/** How long to gather note IDs before asking, so a timeline asks once. */
export const NOTE_BATCH_DELAY_MS = 50;

// ノートの答えは変わらない (配送先はノートを作るときに決まる) ので、覚えておく。
// null は「絞っていない」。
const noteCache = new Map<string, Promise<NoteTargets | null>>();

/**
 * How many answers to keep. タイムラインを長く遡っても覚え続けないよう、超えたら
 * 古いものから捨てる (捨てたノートは、次に描くときにもう一度訊く)。
 */
export const NOTE_CACHE_LIMIT = 2000;
let pending = new Map<string, (v: NoteTargets | null) => void>();
let flushTimer: ReturnType<typeof setTimeout> | null = null;

type RawTargets = { mode?: unknown; hosts?: unknown };

function toMode(v: unknown): 'include' | 'exclude' | undefined {
	return v === 'include' || v === 'exclude' ? v : undefined;
}

function toHosts(v: unknown): TargetHost[] {
	if (!Array.isArray(v)) return [];
	return v.flatMap((h: { host?: unknown; name?: unknown } | null) =>
		h != null && typeof h.host === 'string' ? [{ host: h.host, name: typeof h.name === 'string' ? h.name : null }] : []);
}

function toNoteTargets(v: unknown): NoteTargets | null {
	if (v == null || typeof v !== 'object' || (v as { restricted?: unknown }).restricted !== true) return null;
	const raw = v as RawTargets & { own?: unknown; inherited?: unknown };
	const out: NoteTargets = {};
	const mode = toMode(raw.mode);
	if (mode != null) out.mode = mode;
	if (Array.isArray(raw.hosts)) out.hosts = toHosts(raw.hosts);
	if (raw.own === true) out.own = true;
	if (raw.inherited != null && typeof raw.inherited === 'object') {
		const inherited = raw.inherited as RawTargets;
		out.inherited = { hosts: toHosts(inherited.hosts) };
		const inheritedMode = toMode(inherited.mode);
		if (inheritedMode != null) out.inherited.mode = inheritedMode;
	}
	return out;
}

async function flush(): Promise<void> {
	flushTimer = null;
	const batch = pending;
	pending = new Map();
	const ids = [...batch.keys()];
	for (let start = 0; start < ids.length; start += MAX_NOTE_IDS) {
		const chunk = ids.slice(start, start + MAX_NOTE_IDS);
		let res: Record<string, unknown> = {};
		try {
			res = (await call!<Record<string, unknown>>('plugin/delivery-targets/notes', { noteIds: chunk })) ?? {};
		} catch {
			// 読めなかったノートは覚えずに、次に描くときにもう一度訊く。
			for (const id of chunk) noteCache.delete(id);
		}
		for (const id of chunk) batch.get(id)!(toNoteTargets(res[id]));
	}
}

/**
 * Tells whether a local note narrows its delivery targets. タイムラインの
 * ノートごとに呼ばれるので、まとめて1回で訊き、答えを覚える。
 */
export function noteTargets(noteId: string): Promise<NoteTargets | null> {
	if (call == null) return Promise.resolve(null);
	const cached = noteCache.get(noteId);
	if (cached != null) {
		// 最近使ったものを後ろへ回す (Map は入れた順に並ぶので、先頭が一番古い)。
		noteCache.delete(noteId);
		noteCache.set(noteId, cached);
		return cached;
	}
	const promise = new Promise<NoteTargets | null>(resolve => pending.set(noteId, resolve));
	noteCache.set(noteId, promise);
	while (noteCache.size > NOTE_CACHE_LIMIT) {
		const oldest = noteCache.keys().next().value as string;
		noteCache.delete(oldest);
	}
	flushTimer ??= setTimeout(() => { void flush(); }, NOTE_BATCH_DELAY_MS);
	return promise;
}

// 投稿フォームの返信先・引用元のうち、絞っているもの。フォームの文言は同期で決める
// ので、読めたものをここに置き、置かれたら文言が書き直される。
const parents = shallowReactive(new Map<string, NoteTargets>());
const parentsAsked = new Map<string, number>();
/** How long to wait before asking about the same parent again (読めなかったときのため). */
export const PARENT_RETRY_MS = 30_000;

/**
 * The limits of a note the post form refers to, or null while they are unknown
 * or when it has none. 呼ぶと読み始め、読めたら反応で書き直される。
 */
export function parentTargets(noteId: string): NoteTargets | null {
	const known = parents.get(noteId);
	if (known != null) return known;
	const asked = parentsAsked.get(noteId);
	if (asked == null || Date.now() - asked >= PARENT_RETRY_MS) {
		parentsAsked.set(noteId, Date.now());
		void noteTargets(noteId).then(v => {
			if (v != null) parents.set(noteId, v);
		});
	}
	return null;
}

/** Test hook. */
export function _resetNoteTargetsForTest(): void {
	parents.clear();
	parentsAsked.clear();
	noteCache.clear();
	pending = new Map();
	if (flushTimer != null) clearTimeout(flushTimer);
	flushTimer = null;
}
