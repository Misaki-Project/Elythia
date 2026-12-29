/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { afterEach, expect, test, vi } from 'vitest';
import { cleanup, render, waitFor } from '@testing-library/vue';
import XNote from './XNote.vue';
import { initApi } from './api.js';
import type { XPost } from './api.js';
import { components } from '@/components/index.js';
import { directives } from '@/directives/index.js';

vi.mock('@/utility/misskey-api.js', () => ({ misskeyApi: async () => ({}), misskeyApiGet: async () => ({}) }));
afterEach(() => cleanup());

const emojis = [...'😀😁😂😃😄😅😆😇😈😉😊😋😌😍😎😏😐😑😒😓'];

async function show(kinds: number, detailed: boolean): Promise<{ chips: string[]; more: Element | null }> {
	initApi({ fetch: (async () => new Response('{}')) as never, openMedia: vi.fn() as never, api: vi.fn(async () => []) as never, events: {} as never });
	const post: XPost = {
		id: '1001', entryId: '1001', url: 'https://x.com/a/status/1001', text: 'hello', createdAt: '2026-12-20T00:00:00Z', author: { id: '1', name: 'a', screenName: 'a' },
		photos: [], hasVideo: false, videos: [], counts: { likes: 0, reposts: 0, replies: 0, quotes: 0 }, sensitive: false, state: 'visible',
		// 最後に付いた種類だけ2人が付けている。
		reactions: { counts: Object.fromEntries(emojis.slice(0, kinds).map((e, i) => [e, i === kinds - 1 ? 2 : 1])), quotes: 0 },
	};
	const v = render(XNote, { props: { post, detailed }, global: { components, directives } });
	await waitFor(() => expect(v.container.querySelector('[data-testid="note-reaction"]')).not.toBeNull());
	return {
		chips: [...v.container.querySelectorAll('[data-testid="note-reaction"] img')].map(e => e.getAttribute('alt') ?? ''),
		more: v.container.querySelector('[data-testid="x-post-more-reactions"]'),
	};
}

test('a list shows 16 kinds of reactions and links to the post for the rest', async () => {
	const { chips, more } = await show(20, false);
	// 数の多いものを先に、同じ数なら届いた (先に付いた) 順。
	expect(chips).toEqual([emojis[19], ...emojis.slice(0, 15)]);
	expect(more?.getAttribute('href')).toBe('/plugin/x-mirror/post/1001');
});

test('16 kinds need no link', async () => {
	const { chips, more } = await show(16, false);
	expect(chips).toHaveLength(16);
	expect(more).toBeNull();
});

test('the details of a post show every kind', async () => {
	const { chips, more } = await show(20, true);
	expect(chips).toHaveLength(20);
	expect(more).toBeNull();
});
