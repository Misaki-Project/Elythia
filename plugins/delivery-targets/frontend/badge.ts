/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { messages } from './messages.js';
import type { NoteTargets, TargetHost } from './host.js';

function section(mode: 'include' | 'exclude', hosts: TargetHost[]): string[] {
	const head = mode === 'include' ? messages.badgeInclude : messages.badgeExclude;
	return [`${head}:`, ...hosts.map(h => h.name != null ? `${h.name} (${h.host})` : h.host)];
}

/**
 * The tooltip of a narrowed note's badge. 中身を知らない人 (作者でもモデレーター
 * でもない人) には、絞っていることだけを出す。返信先・引用元から引き継いだ条件は、
 * 作者の指定と分けて出す (#161)。
 */
export function targetsTitle(t: NoteTargets | null): string {
	if (t == null) return '';
	const lines: string[] = [];
	if (t.mode != null && t.hosts != null) lines.push(...section(t.mode, t.hosts));
	if (t.inherited != null) {
		const { mode, hosts } = t.inherited;
		if (mode == null) {
			lines.push(messages.badgeInherited);
		} else if (mode === 'include' && hosts.length === 0) {
			lines.push(`${messages.badgeInherited}:`, messages.nowhere);
		} else {
			lines.push(`${messages.badgeInherited}:`, ...section(mode, hosts));
		}
	}
	return lines.length > 0 ? lines.join('\n') : messages.badge;
}
