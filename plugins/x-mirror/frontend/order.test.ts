/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { expect, test } from 'vitest';
import { linkKind, linkedPostIds, needsTranslation, xRenoteVisibility } from './api.js';

// 宛先を指定する公開範囲は、Xのポストのリノートではフォロワー限定にする (#93)。
test('renotes of X posts never use the specified visibility', () => {
	expect(xRenoteVisibility('specified')).toBe('followers');
	expect(xRenoteVisibility('home')).toBe('home');
	expect(xRenoteVisibility('public')).toBe('public');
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

test('shows the translate button only for posts in another language', () => {
	expect(needsTranslation({ text: 'Hello world', lang: 'en' }, 'ja-JP')).toBe(true);
	expect(needsTranslation({ text: 'こんにちは', lang: 'ja' }, 'ja-JP')).toBe(false);
	expect(needsTranslation({ text: 'Hello', lang: 'en' }, 'en-US')).toBe(false);
	// 言語の無いポスト (メディアだけ・URLだけ・絵文字だけ) には出さない。
	expect(needsTranslation({ text: 'https://t.co/abc', lang: 'zxx' }, 'ja')).toBe(false);
	expect(needsTranslation({ text: 'https://t.co/abc', lang: 'en' }, 'ja')).toBe(false);
	expect(needsTranslation({ text: '🎉🎉', lang: 'und' }, 'ja')).toBe(false);
	expect(needsTranslation({ text: '', lang: 'en' }, 'ja')).toBe(false);
	// 言語が分からなければ本文から決める: 仮名があれば日本語。
	expect(needsTranslation({ text: '今日はいい天気' }, 'ja')).toBe(false);
	expect(needsTranslation({ text: 'Nice weather today' }, 'ja')).toBe(true);
	expect(needsTranslation({ text: 'すごい', lang: 'qst' }, 'ja')).toBe(false);
	expect(needsTranslation({ text: 'wow', lang: 'und' }, 'ja')).toBe(true);
	expect(needsTranslation({ text: '你好世界' }, 'ja')).toBe(true);
});
