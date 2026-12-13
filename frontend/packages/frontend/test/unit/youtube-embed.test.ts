/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { describe, expect, test, vi } from 'vitest';
import { isYouTubeVideoId, youTubeEmbedUrl } from '@/utility/youtube-embed.js';

const mocks = vi.hoisted(() => ({ popup: vi.fn((..._args: unknown[]) => ({ dispose: vi.fn() })) }));
vi.mock('@/os.js', () => ({ popup: (...args: unknown[]) => mocks.popup(...args) }));
vi.mock('@/server-plugins.generated.js', () => ({ serverPlugins: [] }));

describe('YouTube embed (#89)', () => {
	test('only a video ID becomes a player URL', () => {
		expect(youTubeEmbedUrl('dQw4w9WgXcQ')).toBe('https://www.youtube-nocookie.com/embed/dQw4w9WgXcQ?autoplay=1&rel=0');
		for (const bad of ['', 'dQw4w9WgXc', 'dQw4w9WgXcQQ', 'dQw4w9WgX/Q', 'dQw4w9WgX?Q', '../../aaaaa']) {
			expect(youTubeEmbedUrl(bad)).toBeNull();
			expect(isYouTubeVideoId(bad)).toBe(false);
		}
		expect(isYouTubeVideoId(12345678901)).toBe(false);
	});

	test('openYouTubePlayer opens the host modal only for a video ID', async () => {
		const { openYouTubePlayer } = await import('@/plugin-api.js');
		expect(await openYouTubePlayer('not an id')).toBe(false);
		expect(mocks.popup).not.toHaveBeenCalled();
		expect(await openYouTubePlayer('dQw4w9WgXcQ', 'title')).toBe(true);
		expect(mocks.popup).toHaveBeenCalledTimes(1);
		const [, props, events] = mocks.popup.mock.calls[0] as [unknown, Record<string, unknown>, { closed: () => void }];
		expect(props).toEqual({ videoId: 'dQw4w9WgXcQ', title: 'title' });
		events.closed();
		expect(mocks.popup.mock.results[0].value.dispose).toHaveBeenCalled();
	});
});
