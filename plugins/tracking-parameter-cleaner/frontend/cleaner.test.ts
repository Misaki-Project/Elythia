/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { expect, test } from 'vitest';
import { cleanTrackingParameters } from './cleaner.js';

const status = 'https://x.com/example/status/1234567890123456789';

test.each([
	[`${status}?a=3Qsc5gKJv9RfdM1cI20`, status],
	[`${status}?a=3Qsc5gKJv9RfdM1cI20&s=20`, status],
	[`${status}?s=20&a=3Qsc5gKJv9RfdM1cI20`, status],
	// X が共有のパラメータのキーをランダムにしたので、どんなキーでもすべて落とす。
	[`${status}?qZ=3Qsc5gKJv9RfdM1cI20`, status],
	[`${status}?7k=abc&s=20&lang=ja`, status],
	[`${status}?k`, status],
	[`${status}?token=abc&url=%E0%A4%A`, status],
	[`${status}/photo/1?xY=1#frag`, `${status}/photo/1#frag`],
	[`${status}/video/1?xY=1`, `${status}/video/1`],
	['https://mobile.twitter.com/i/web/status/1234567890123456789?xY=1', 'https://mobile.twitter.com/i/web/status/1234567890123456789'],
	['https://twitter.com/example/status/1234567890123456789?a=xxxx', 'https://twitter.com/example/status/1234567890123456789'],
	['https://x.com/i/status/1234567890123456789?a=xxxx', 'https://x.com/i/status/1234567890123456789'],
])('removes the whole query from X status links: %s', (input, expected) => {
	expect(cleanTrackingParameters(`見て ${input} です`)).toBe(`見て ${expected} です`);
});

test.each([
	'https://x.com/search?q=elythia&a=xxxx',
	'https://x.com/intent/post?text=hello',
	'https://x.com:8443/example/status/1234567890123456789?xY=1',
	'https://x.com.example.com/example/status/1234567890123456789?xY=1',
	`\`${status}?xY=1\``,
	'https://x.com/example?a=xxxx',
	'https://example.com/example/status/1234567890123456789?a=xxxx',
	'https://youtube.com/watch?v=abc&a=xxxx',
])('keeps unknown keys outside X status links: %s', input => {
	expect(cleanTrackingParameters(input)).toBe(input);
});
