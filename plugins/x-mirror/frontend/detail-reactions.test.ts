/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { afterEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/vue';
import DetailPage from './DetailPage.vue';
import { initApi } from './api.js';
import { components } from '@/components/index.js';
import { directives } from '@/directives/index.js';
import { customEmojis, customEmojisMap } from '@/custom-emojis.js';

vi.mock('@/utility/misskey-api.js', () => ({ misskeyApi: async () => ({}), misskeyApiGet: async () => ({}) }));
vi.mock('./XNote.vue', () => ({ __esModule: true, default: { template: '<div></div>' } }));
afterEach(() => cleanup());

// カスタム絵文字が `:misaki@.:` という文字のまま出ていた。
test('the reaction tabs draw custom emojis instead of their names', async () => {
	const misaki = { name: 'misaki', url: 'https://files.example/misaki.png' };
	customEmojisMap.set('misaki', misaki as never);
	customEmojis.value = [misaki] as never;
	const post = {
		id: '1001', url: 'https://x.com/a/status/1001', text: 'hello', createdAt: '2026-12-20T00:00:00Z', author: { id: '1', name: 'a', screenName: 'a' },
		photos: [], hasVideo: false, videos: [], counts: { likes: 0, reposts: 0, replies: 0, quotes: 0 }, sensitive: false, state: 'visible',
		reactions: { counts: { ':misaki@.:': 2, '👍': 1 }, quotes: 0 },
	};
	const answers: Record<string, unknown> = { show: { post }, 'local-quotes': { notes: [], untilId: '', more: false }, reactions: [] };
	initApi({
		fetch: (async (path: string) => new Response(JSON.stringify(answers[path.split('/').at(-1) ?? ''] ?? {}), { headers: { 'Content-Type': 'application/json' } })) as never,
		openMedia: vi.fn() as never, api: vi.fn(async () => []) as never, events: {} as never,
	});
	const v = render(DetailPage, { props: { postId: '1001' }, global: { components, directives } });
	const tab = await waitFor(() => {
		const found = [...v.container.querySelectorAll('[role="tab"], button')].find(b => b.querySelector('.ti-icons') != null);
		if (found == null) throw new Error('no reaction tab');
		return found;
	});
	await fireEvent.click(tab);
	const tabs = await waitFor(() => {
		const found = [...v.container.querySelectorAll('[data-testid="x-detail-reaction-tab"]')];
		expect(found).toHaveLength(2);
		return found;
	});
	await waitFor(() => expect(tabs[0].querySelector('img')).not.toBeNull());
	expect(tabs[0].querySelector('img')?.getAttribute('src')).toContain('misaki');
	expect(tabs[0].textContent?.trim()).toBe('2');
	expect(tabs[1].querySelector('img')).not.toBeNull();
});
