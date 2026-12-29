/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { messages } from './messages.js';
import { followerCounts, parentTargets } from './host.js';
import type { NoteTargets } from './host.js';
import type { NoteOptionContext } from '@/plugin-api.js';

/** The value sent as notes/create pluginOptions["delivery-targets"]. */
export type DeliveryTargetsOption = {
	mode: 'include' | 'exclude';
	hosts: string[];
};

/** Up to how many hosts one note may list (the backend's MaxHosts). */
export const MAX_HOSTS = 100;

export function emptyOption(): DeliveryTargetsOption {
	return { mode: 'include', hosts: [] };
}

/** Reads a stored value back, falling back to an empty choice for anything else. */
export function toOption(value: unknown): DeliveryTargetsOption {
	if (value == null || typeof value !== 'object') return emptyOption();
	const v = value as Partial<DeliveryTargetsOption>;
	const mode = v.mode === 'exclude' ? 'exclude' : 'include';
	const hosts = Array.isArray(v.hosts) ? v.hosts.filter((h): h is string => typeof h === 'string') : [];
	return { mode, hosts };
}

/**
 * Whether the value narrows anything. サーバーを1つも指定していなければ、
 * どちらのモードでも何も絞らない (指定が無いのと同じ) ので送らない。
 */
export function isSet(value: unknown): boolean {
	if (value == null || typeof value !== 'object') return false;
	return toOption(value).hosts.length > 0;
}

/**
 * Turns what was typed or pasted into a host, the way the backend does
 * (NormalizeHost): a URL gives its host, a leading @ and a trailing dot are
 * dropped, letters are lowered. IDN は送った先のサーバーで punycode にそろえる。
 * 形の判定もサーバーが行うので、ここでは空かどうかだけを見る。
 */
export function normalizeHost(input: string): string | null {
	let s = input.trim();
	if (s.includes('://')) {
		try {
			s = new URL(s).host;
		} catch {
			return null;
		}
	}
	s = s.replace(/^@/, '').replace(/\.$/, '').toLowerCase();
	if (s === '' || /\s|\//.test(s)) return null;
	return s;
}

/** Adds hosts (comma, space or newline separated) without duplicates. */
export function addHosts(option: DeliveryTargetsOption, input: string): DeliveryTargetsOption {
	const hosts = [...option.hosts];
	for (const part of input.split(/[\s,、]+/)) {
		const host = normalizeHost(part);
		if (host == null || hosts.includes(host) || hosts.length >= MAX_HOSTS) continue;
		hosts.push(host);
	}
	return { ...option, hosts };
}

export function removeHost(option: DeliveryTargetsOption, host: string): DeliveryTargetsOption {
	return { ...option, hosts: option.hosts.filter(h => h !== host) };
}

/** Adds or removes one host, as the followers' server list toggles it. */
export function setHost(option: DeliveryTargetsOption, host: string, selected: boolean): DeliveryTargetsOption {
	if (selected) return addHosts(option, host);
	const normalized = normalizeHost(host);
	return normalized == null ? option : removeHost(option, normalized);
}

/** The post form line for a set value (null when nothing is narrowed). */
export function summarize(value: unknown): string | null {
	if (!isSet(value)) return null;
	const option = toOption(value);
	return messages.summary(option.mode === 'include', option.hosts.length, followersOf(option.hosts));
}

/**
 * Counts the followers on hosts. 人数は、フォロワーのいるサーバーの一覧を読んだ後
 * だけ出す (読む前は null)。一覧に無いサーバーは0人と数える。0人なら文言は
 * 人数を出さない。
 */
function followersOf(hosts: string[]): number | null {
	const counts = followerCounts.value;
	return counts == null ? null : hosts.reduce((sum, h) => sum + (counts.get(h) ?? 0), 0);
}

/**
 * Combines two conditions the way the backend does (inherit.go の combine):
 * 両方で許すサーバーだけが残る。
 */
export function combine(a: DeliveryTargetsOption, b: DeliveryTargetsOption): DeliveryTargetsOption {
	if (a.mode === 'include') return { mode: 'include', hosts: a.hosts.filter(h => b.hosts.includes(h) === (b.mode === 'include')) };
	if (b.mode === 'include') return combine(b, a);
	return { mode: 'exclude', hosts: [...new Set([...a.hosts, ...b.hosts])] };
}

/**
 * The whole condition of a note of the signed-in user, or null when a part of
 * it is someone else's (他人の絞りの中身は画面に出さない)。
 */
function knownCondition(t: NoteTargets): DeliveryTargetsOption | null {
	if (t.own !== true) return null;
	const own = t.mode != null ? { mode: t.mode, hosts: (t.hosts ?? []).map(h => h.host) } : null;
	if (t.inherited == null) return own;
	if (t.inherited.mode == null) return null;
	const inherited = { mode: t.inherited.mode, hosts: t.inherited.hosts.map(h => h.host) };
	return own == null ? inherited : combine(own, inherited);
}

/** What the note being written will inherit (#161). */
export type Inheritance = {
	from: 'reply' | 'quote' | 'both';
	/** The inherited condition, when every part of it is the user's own. */
	condition: DeliveryTargetsOption | null;
};

/** Reads what the replied and quoted notes hand down, or null when nothing. */
export function inheritance(context: NoteOptionContext): Inheritance | null {
	const reply = context.replyId != null ? parentTargets(context.replyId) : null;
	const quote = context.quoteId != null ? parentTargets(context.quoteId) : null;
	const sources = [reply, quote].filter(t => t != null);
	if (sources.length === 0) return null;
	const conditions = sources.map(knownCondition);
	return {
		from: sources.length === 2 ? 'both' : reply != null ? 'reply' : 'quote',
		condition: conditions.includes(null) ? null : (conditions as DeliveryTargetsOption[]).reduce(combine),
	};
}

/**
 * The post form line while no value is set. 自分のノートへの返信・引用のときだけ
 * 中身も出す。
 */
export function describeInheritance(context: NoteOptionContext): string | null {
	const inherited = inheritance(context);
	if (inherited == null) return null;
	const { from, condition } = inherited;
	if (condition == null) return messages.inherits(from);
	return messages.inheritsDetail(from, reachesNowhere(condition) ? messages.nowhere : messages.summary(condition.mode === 'include', condition.hosts.length, null));
}

function reachesNowhere(option: DeliveryTargetsOption): boolean {
	return option.mode === 'include' && option.hosts.length === 0;
}

/**
 * The text next to the dialog's clear button. 未設定 (サーバーを1つも選んで
 * いない) なら、どちらのモードでも絞らないので、すべてのサーバーで連合できると出す。
 * 数えるのは本人の指定の分だけで、引き継ぎがあればその旨を添える (#161)。
 */
export function describeTargets(value: unknown, context: NoteOptionContext = { replyId: null, quoteId: null }): string {
	const option = toOption(value);
	const inherited = inheritance(context);
	const set = option.hosts.length > 0;
	if (inherited == null) return set ? messages.footer(option.mode === 'include', option.hosts.length, followersOf(option.hosts)) : messages.footerAll;
	// 組み合わせるとどこにも届かないことは、引き継ぐ中身が全部自分のものの
	// ときだけ出す。他人の絞りで出すと、選んだサーバーが相手の一覧に入っているか
	// どうかが分かってしまう。
	if (inherited.condition != null && reachesNowhere(set ? combine(option, inherited.condition) : inherited.condition)) return messages.nowhere;
	if (!set) return describeInheritance(context)!;
	return `${messages.footer(option.mode === 'include', option.hosts.length, followersOf(option.hosts))}\n${messages.inheritsToo(inherited.from)}`;
}
