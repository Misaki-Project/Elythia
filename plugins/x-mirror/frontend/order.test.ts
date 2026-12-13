/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { expect, test } from 'vitest';
import { linkedPostIds, xRenoteVisibility } from './api.js';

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
