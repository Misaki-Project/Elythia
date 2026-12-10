/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { messages } from './messages.js';
import type { NoteTargets } from './host.js';

/**
 * The tooltip of a narrowed note's badge. 中身を知らない人 (作者でもモデレーター
 * でもない人) には、絞っていることだけを出す。
 */
export function targetsTitle(t: NoteTargets | null): string {
	if (t == null) return '';
	if (t.mode == null || t.hosts == null) return messages.badge;
	const head = t.mode === 'include' ? messages.badgeInclude : messages.badgeExclude;
	const lines = t.hosts.map(h => h.name != null ? `${h.name} (${h.host})` : h.host);
	return [`${head}:`, ...lines].join('\n');
}
