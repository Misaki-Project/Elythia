/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { messages } from './messages.js';
import { followerCounts } from './host.js';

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
 * The text next to the dialog's clear button. 未設定 (サーバーを1つも選んで
 * いない) なら、どちらのモードでも絞らないので、すべてのサーバーで連合できると出す。
 */
export function describeTargets(value: unknown): string {
	const option = toOption(value);
	if (option.hosts.length === 0) return messages.footerAll;
	return messages.footer(option.mode === 'include', option.hosts.length, followersOf(option.hosts));
}
