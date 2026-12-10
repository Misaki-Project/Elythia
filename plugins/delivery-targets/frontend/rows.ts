/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { normalizeHost } from './option.js';
import type { FollowerHost } from './host.js';

/** One line of the server list. count は、フォロワーの一覧に無いサーバーでは null。 */
export type ServerRow = { host: string; name: string | null; count: number | null };

/**
 * Builds the server list: servers chosen by hand (not among the followers')
 * first, so they can be unchecked, then the followers' servers, most
 * followers first. query は、ホストか名前に含まれる行だけに絞る。names は、
 * 広げた検索で見つけたサーバーの名前 (選んだ行に名前を出すため)。
 */
export function serverRows(followers: FollowerHost[], selected: string[], query: string, names: ReadonlyMap<string, string | null> = new Map()): ServerRow[] {
	const known = new Set(followers.map(f => f.host));
	const rows: ServerRow[] = [
		...selected.filter(h => !known.has(h)).map(h => ({ host: h, name: names.get(h) ?? null, count: null })),
		...followers.map(f => ({ host: f.host, name: f.name, count: f.count })),
	];
	const q = query.trim().toLowerCase();
	if (q === '') return rows;
	return rows.filter(r => r.host.includes(q) || (r.name?.toLowerCase().includes(q) ?? false));
}

/**
 * Adds the servers found by the wider search to the rows, after them and
 * without duplicates. 入力がホストの形をしていれば、知らないサーバーでも行に
 * 足す (まだ連合していないサーバーも選べるように)。
 */
export function withFound(rows: ServerRow[], found: { host: string; name: string | null }[], query: string): ServerRow[] {
	const seen = new Set(rows.map(r => r.host));
	const out = [...rows];
	for (const f of found) {
		if (seen.has(f.host)) continue;
		seen.add(f.host);
		out.push({ host: f.host, name: f.name, count: null });
	}
	const typed = normalizeHost(query);
	if (typed != null && typed.includes('.') && !seen.has(typed)) {
		out.push({ host: typed, name: null, count: null });
	}
	return out;
}
