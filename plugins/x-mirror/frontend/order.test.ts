/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { expect, test } from 'vitest';
import { byEngagement, xRenoteVisibility } from './api.js';

const note = (id: string, reactions: Record<string, number>, renoteCount: number, createdAt: string) => ({ id, reactions, renoteCount, repliesCount: 99, createdAt });

// 反応の多い順(リアクションとリノートの和。返信は入れない)、同じなら新しい順 (#93)。
test('notes about a post are ordered by reactions plus renotes, then newest first', () => {
	const notes = [
		note('old-quiet', {}, 0, '2026-12-01T00:00:00Z'),
		note('reacted', { '👍': 2, ':blob@.:': 1 }, 0, '2026-12-02T00:00:00Z'),
		note('renoted', {}, 4, '2026-12-03T00:00:00Z'),
		note('new-quiet', {}, 0, '2026-12-04T00:00:00Z'),
		note('tie-new', { '🎉': 3 }, 0, '2026-12-05T00:00:00Z'),
	];
	expect([...notes].sort(byEngagement).map(n => n.id)).toEqual(['renoted', 'tie-new', 'reacted', 'new-quiet', 'old-quiet']);
});

// 宛先を指定する公開範囲は、Xのポストのリノートではフォロワー限定にする (#93)。
test('renotes of X posts never use the specified visibility', () => {
	expect(xRenoteVisibility('specified')).toBe('followers');
	expect(xRenoteVisibility('home')).toBe('home');
	expect(xRenoteVisibility('public')).toBe('public');
});
