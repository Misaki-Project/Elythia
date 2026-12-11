/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { expect, test } from 'vitest';
import * as pluginAPI from '@/plugin-api.js';

test('plugins get the same note component the timelines use', async () => {
	// 遅延読み込みの中身が、タイムラインと同じ MkNote であること(似た別の部品ではなく)。
	const loader = (pluginAPI.MkNote as unknown as { __asyncLoader: () => Promise<unknown> }).__asyncLoader;
	expect(typeof loader).toBe('function');
	const [loaded, timelineNote] = await Promise.all([loader(), import('@/components/MkNote.vue')]);
	expect(loaded).toBe(timelineNote.default);
});
