/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { expect, test } from 'vitest';
import { byEngagement, linkKind, linkedPostIds, noteGone, xRenoteVisibility } from './api.js';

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

// 記録を消してもらうのは、ノートが消えていたときだけ (#93)。見られないだけのものは残す。
test('only a missing note counts as gone', () => {
	expect(noteGone({ code: 'NO_SUCH_NOTE' })).toBe(true);
	expect(noteGone({ code: 'NO_SUCH_NOTE_X' })).toBe(false);
	expect(noteGone({ code: 'CREDENTIAL_REQUIRED' })).toBe(false);
	expect(noteGone(new Error('network'))).toBe(false);
	expect(noteGone(null)).toBe(false);
});

// 投稿したノートがどのポストへのリンクか。サーバーと同じく文末の句読点を外し、同じポストは1回。
test('linked post ids follow the server', () => {
	expect(linkedPostIds('見て https://x.com/a/status/1。 https://twitter.com/b/status/2?s=20 https://x.com/a/status/1')).toEqual(['1', '2']);
	expect(linkedPostIds('https://mobile.x.com/i/web/status/3 https://x.com/a https://example.com/a/status/4')).toEqual(['3']);
	expect(linkedPostIds('リンクなし')).toEqual([]);
});

// リノートか引用かも、サーバーと同じ決め方で決める。リンク1つだけならリノート。
test('link kind follows the server', () => {
	expect(linkKind('  https://twitter.com/a/status/1?s=20\n')).toBe('renote');
	expect(linkKind('https://x.com/a/status/1')).toBe('renote');
	expect(linkKind('https://x.com/a/status/1.')).toBe('quote');
	expect(linkKind('見て https://x.com/a/status/1')).toBe('quote');
	expect(linkKind('https://x.com/a/status/1 https://x.com/a/status/1')).toBe('quote');
	expect(linkKind('https://example.com/a')).toBe('quote');
});
