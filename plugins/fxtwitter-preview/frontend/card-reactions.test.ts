/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, render, waitFor } from '@testing-library/vue';
import FxPreview from './FxPreview.vue';
import { initApi } from './api.js';
import { _resetXMirrorLinksForTest, setXMirrorReaction, xMirrorReactions } from './x-mirror-links.js';
import type { PreviewResponse } from './api.js';
import type { PluginHost, PreviewContext, PreviewInput } from '@/plugin-api.js';
import { components } from '@/components/index.js';
import { directives } from '@/directives/index.js';

vi.mock('@/server-plugins.generated.js', () => ({ serverPlugins: [] }));

const globals = { components, directives };
const input = { kind: 'url', href: 'https://x.com/alice/status/1234567890' } satisfies PreviewInput;
const context: PreviewContext = { detail: true, revealed: true, active: true, inViewport: true, source: { kind: 'note', noteId: 'note-1' } };
// x-mirror が無いときは null (plugin/x-mirror/me が失敗する)。
let mirror: { post: boolean } | null;
let summary: Record<string, unknown> | 'fail';
let calls: { path: string; params: Record<string, unknown> }[];

beforeEach(() => {
	_resetXMirrorLinksForTest();
	calls = [];
	mirror = { post: true };
	summary = {};
	initApi((async (path: string, params: Record<string, unknown> = {}) => {
		calls.push({ path, params });
		if (path === 'plugin/x-mirror/me') {
			if (mirror == null) throw new Error('no x-mirror');
			return { policy: { post: mirror.post, profile: mirror.post } };
		}
		if (path === 'plugin/x-mirror/reactions/summary') {
			if (summary === 'fail') throw new Error('summary failed');
			return { posts: summary };
		}
		if (path === 'plugin/x-mirror/react' || path === 'plugin/x-mirror/unreact') return null;
		throw new Error(`unexpected ${path}`);
	}) as PluginHost['api'], async () => new Response(null, { status: 404 }));
});
afterEach(() => cleanup());

function data(id = '1234567890'): PreviewResponse {
	return {
		state: 'ready',
		post: {
			id, url: `https://x.com/alice/status/${id}`, text: 'hello', createdAt: '2026-12-01T00:00:00Z',
			author: { name: 'Alice', screenName: 'alice', profileUrl: 'https://x.com/alice' },
			likes: 0, reposts: 0, quotes: 0, replies: 0, images: [], hasVideo: false,
		},
	} as unknown as PreviewResponse;
}

// fxtwitter-preview だけのサーバーでは、リアクションを聞かず、何も出さず、エラーも出さない。
test('the card works alone without x-mirror', async () => {
	mirror = null;
	const v = render(FxPreview, { props: { input, data: data(), context }, global: globals });
	await waitFor(() => expect(calls.some(c => c.path === 'plugin/x-mirror/me')).toBe(true));
	await new Promise(r => window.setTimeout(r, 20));
	expect(v.container.querySelector('[data-fx-react]')).toBeNull();
	expect(calls.some(c => c.path === 'plugin/x-mirror/reactions/summary')).toBe(false);
	expect(v.container.textContent).toContain('hello');
	expect(window.document.body.textContent).not.toContain('リアクションできませんでした');
});

// x-mirror でポストを見られないロールにも、出さない。
test('the card shows no reactions when x-mirror posts are not allowed', async () => {
	mirror = { post: false };
	const v = render(FxPreview, { props: { input, data: data(), context }, global: globals });
	await waitFor(() => expect(calls.some(c => c.path === 'plugin/x-mirror/me')).toBe(true));
	await new Promise(r => window.setTimeout(r, 20));
	expect(v.container.querySelector('[data-fx-react]')).toBeNull();
	expect(calls.some(c => c.path === 'plugin/x-mirror/reactions/summary')).toBe(false);
});

// 並んだカードのリアクションは、1回にまとめて聞く。
test('cards ask x-mirror for their reactions together', async () => {
	summary = { 1234567890: { counts: { '👍': 2 }, mine: '👍' } };
	const [a, b] = await Promise.all([xMirrorReactions('1234567890'), xMirrorReactions('2234567890')]);
	expect(a).toEqual({ counts: { '👍': 2 }, mine: '👍' });
	expect(b).toBeNull();
	const asked = calls.filter(c => c.path === 'plugin/x-mirror/reactions/summary');
	expect(asked).toHaveLength(1);
	expect(asked[0].params.postIds).toEqual(['1234567890', '2234567890']);
});

// 聞けなかったときも、エラーにせず「無い」として扱う。
test('a failed summary is treated as no reactions', async () => {
	summary = 'fail';
	await expect(xMirrorReactions('1234567890')).resolves.toBeNull();
	const v = render(FxPreview, { props: { input, data: data(), context }, global: globals });
	await waitFor(() => expect(v.container.querySelector('[data-fx-react]')).toBeTruthy());
	expect(window.document.body.textContent).not.toContain('リアクションできませんでした');
});

// 種類が多いときは本体のタイムラインと同じ数まで出し、残りは x-mirror の詳細へつなぐ。
test('the card limits the kinds of reactions and links to x-mirror', async () => {
	const emojis = [...'😀😁😂😃😄😅😆😇😈😉😊😋😌😍😎😏😐😑😒😓'];
	summary = { 1234567890: { counts: Object.fromEntries(emojis.map(e => [e, 1])) } };
	const v = render(FxPreview, { props: { input, data: data(), context }, global: globals });
	await waitFor(() => expect(v.container.querySelectorAll('[data-testid="note-reaction"]')).toHaveLength(16));
	expect(v.container.querySelector('[data-fx-more-reactions]')?.getAttribute('href')).toBe('/plugin/x-mirror/post/1234567890');
});

test('the card shows the x-mirror reactions and a react button', async () => {
	summary = { 1234567890: { counts: { '🎉': 3 } } };
	const v = render(FxPreview, { props: { input, data: data(), context }, global: globals });
	await waitFor(() => expect(v.container.querySelector('[data-fx-react]')?.textContent).toContain('3'));
	await setXMirrorReaction('1234567890', '👍');
	await setXMirrorReaction('1234567890', null);
	expect(calls.filter(c => c.path.startsWith('plugin/x-mirror/') && c.path.endsWith('react')).map(c => [c.path, c.params])).toEqual([
		['plugin/x-mirror/react', { postId: '1234567890', reaction: '👍' }],
		['plugin/x-mirror/unreact', { postId: '1234567890' }],
	]);
});
