/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, render, waitFor } from '@testing-library/vue';
import FxPreview from './FxPreview.vue';
import FxRichText from './FxRichText.vue';
import { initApi } from './api.js';
import { _resetXMirrorLinksForTest, xMirrorLinks } from './x-mirror-links.js';
import type { PreviewResponse } from './api.js';
import type { PluginHost, PreviewContext, PreviewInput } from '@/plugin-api.js';
import { components } from '@/components/index.js';
import { directives } from '@/directives/index.js';

vi.mock('@/server-plugins.generated.js', () => ({ serverPlugins: [] }));

const globals = { components, directives };
const input = { kind: 'url', href: 'https://x.com/alice/status/1234567890' } satisfies PreviewInput;
const context: PreviewContext = { detail: true, revealed: true, active: true, inViewport: true, source: { kind: 'note', noteId: 'note-1' } };
let policy: { post: boolean; profile: boolean } | null;

beforeEach(() => {
	_resetXMirrorLinksForTest();
	policy = { post: true, profile: true };
	initApi((async (path: string) => {
		if (path === 'plugin/x-mirror/me') {
			if (policy == null) throw new Error('no x-mirror');
			return { policy };
		}
		throw new Error(`unexpected ${path}`);
	}) as PluginHost['api'], async () => new Response(null, { status: 404 }));
});
afterEach(() => cleanup());

function data(): PreviewResponse {
	return {
		state: 'ready',
		post: {
			id: '1234567890', url: input.href, text: '@bob 見て', createdAt: '2026-12-01T00:00:00Z',
			textEntities: [{ kind: 'mention', start: 0, end: 4, display: '@bob', href: 'https://x.com/bob' }],
			author: { name: 'Alice', screenName: 'alice', profileUrl: 'https://x.com/alice' },
			likes: 0, reposts: 0, quotes: 0, replies: 0, images: [], hasVideo: false,
			quote: { id: '999', url: 'https://x.com/carol/status/999', text: 'q', createdAt: '2026-11-30T00:00:00Z', author: { name: 'Carol', screenName: 'carol', profileUrl: 'https://x.com/carol' }, images: [], hasVideo: false },
		},
	} as unknown as PreviewResponse;
}

// x-mirror で見られるときは、カードから x-mirror の画面へつなぐ (#96)。
test('the card links to x-mirror when the viewer may open it', async () => {
	const v = render(FxPreview, { props: { input, data: data(), context }, global: globals });
	await waitFor(() => expect(v.container.querySelector('[data-fx-x-mirror-post]')).toBeTruthy());
	expect(v.container.querySelector('[data-fx-x-mirror-post]')?.getAttribute('href')).toBe('/plugin/x-mirror/post/1234567890');
	expect(v.container.querySelector('[data-fx-x-mirror-quote]')?.getAttribute('href')).toBe('/plugin/x-mirror/post/999');
	const hrefs = Array.from(v.container.querySelectorAll('a')).map(a => a.getAttribute('href'));
	expect(hrefs).toContain('/plugin/x-mirror/user/alice');
	expect(hrefs).toContain('/plugin/x-mirror/user/carol');
	expect(hrefs).toContain('/plugin/x-mirror/user/bob');
	expect(hrefs).not.toContain('https://x.com/alice');
});

// 見られないとき (ロールで止められている、x-mirror が無い) は、今までどおり X へのリンク。
test.each([
	['denied by role', { post: false, profile: false }],
	['x-mirror missing', null],
])('the card keeps the X links when %s', async (_name, p) => {
	policy = p;
	const v = render(FxPreview, { props: { input, data: data(), context }, global: globals });
	await waitFor(() => expect(Array.from(v.container.querySelectorAll('a')).some(a => a.getAttribute('href') === 'https://x.com/alice')).toBe(true));
	// x-mirror への問い合わせが終わってから見る (終わる前は、どの場合も X へのリンク)。
	await xMirrorLinks();
	await new Promise(resolve => window.setTimeout(resolve, 0));
	expect(v.container.querySelector('[data-fx-x-mirror-post]')).toBeNull();
	expect(Array.from(v.container.querySelectorAll('a')).some(a => a.getAttribute('href')?.startsWith('/plugin/x-mirror/'))).toBe(false);
});

test('xMirrorLinks asks once, and again after a failure', async () => {
	policy = null;
	expect(await xMirrorLinks()).toEqual({ post: false, profile: false });
	policy = { post: true, profile: false };
	expect(await xMirrorLinks()).toEqual({ post: true, profile: false });
	policy = { post: false, profile: false };
	expect(await xMirrorLinks()).toEqual({ post: true, profile: false });
});

test('FxRichText sends valid mentions to mentionTo and keeps others', () => {
	const v = render(FxRichText, {
		props: {
			text: '@bob @bad-name',
			entities: [
				{ kind: 'mention', start: 0, end: 4, display: '@bob', href: 'https://x.com/bob' },
				{ kind: 'mention', start: 5, end: 14, display: '@bad-name', href: 'https://x.com/bad' },
			],
			mentionTo: (h: string) => `/u/${h}`,
		},
		global: globals,
	});
	expect(v.container.querySelector('[data-fx-mention]')?.getAttribute('href')).toBe('/u/bob');
	expect(v.container.querySelector('a[href="https://x.com/bad"]')).toBeTruthy();
});
