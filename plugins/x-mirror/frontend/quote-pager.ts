/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { ref } from 'vue';
import type { Ref } from 'vue';

/** One page of `/local-quotes`. */
export type QuotePage<N> = { notes: N[]; untilId: string; more: boolean };

// 「Elythiaでの反応」の一覧は、最初に5件、続きは10件ずつ読む (#102)。
export const firstPageSize = 5;
export const nextPageSize = 10;

/**
 * Pages the Elythia notes reacting to an X post, newest first (#102)。
 * 同じノートは二度並べない (自分で作ったものを先に足したあとに、続きで来ても)。
 * 失敗の扱いは本体の一覧と同じ: 最初の読み込みが落ちたら error を立てて再読み込みを
 * 出し、続きが落ちたら「もっと見る」を残して押し直せるようにする。
 */
export function createQuotePager<N extends { id: string }>(load: (untilId: string, limit: number) => Promise<QuotePage<N>>): {
	items: Ref<N[] | null>;
	more: Ref<boolean>;
	loading: Ref<boolean>;
	error: Ref<boolean>;
	reset: () => Promise<void>;
	loadMore: () => Promise<void>;
	prepend: (note: N) => void;
} {
	const items = ref<N[] | null>(null) as Ref<N[] | null>;
	const more = ref(false);
	const loading = ref(false);
	const error = ref(false);
	let untilId = '';
	let generation = 0;

	async function fetchPage(first: boolean): Promise<void> {
		const mine = first ? ++generation : generation;
		loading.value = true;
		try {
			const page = await load(first ? '' : untilId, first ? firstPageSize : nextPageSize);
			if (mine !== generation) return;
			const current = first ? [] : items.value ?? [];
			const seen = new Set(current.map(n => n.id));
			items.value = [...current, ...page.notes.filter(n => !seen.has(n.id))];
			untilId = page.untilId;
			more.value = page.more;
		} catch {
			if (mine !== generation) return;
			if (first) error.value = true;
		} finally {
			if (mine === generation) loading.value = false;
		}
	}

	return {
		items,
		more,
		loading,
		error,
		reset: () => {
			items.value = null;
			more.value = false;
			error.value = false;
			untilId = '';
			return fetchPage(true);
		},
		loadMore: () => (loading.value || !more.value ? Promise.resolve() : fetchPage(false)),
		prepend: note => {
			if (items.value == null || items.value.some(n => n.id === note.id)) return;
			items.value = [note, ...items.value];
		},
	};
}

/**
 * Groups renote notes by their author, newest note first (#102)。
 * URLだけのリノートは本文が空なので、ノートとしてではなく「誰がリノートしたか」で出す。
 * 同じ人の何回分かを数え、代表にはその人の一番新しいノートを使う。
 */
export function groupRenoters<N extends { userId: string; createdAt: string }>(notes: N[]): { note: N; count: number }[] {
	const byUser = new Map<string, { note: N; count: number }>();
	for (const note of notes) {
		const current = byUser.get(note.userId);
		if (current == null) {
			byUser.set(note.userId, { note, count: 1 });
		} else {
			current.count++;
			if (note.createdAt > current.note.createdAt) current.note = note;
		}
	}
	return [...byUser.values()].sort((a, b) => b.note.createdAt.localeCompare(a.note.createdAt));
}
