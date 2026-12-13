/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { expect, test, vi } from 'vitest';
import { defineComponent, h, inject } from 'vue';
import { render } from '@testing-library/vue';

const mocks = vi.hoisted(() => ({
	popupMenu: vi.fn(async (..._args: unknown[]) => {}),
	show: vi.fn((..._args: unknown[]) => {}),
	confirm: vi.fn(async (..._args: unknown[]) => ({ canceled: false })),
	prefer: { confirmOnReact: false } as Record<string, unknown>,
}));
vi.mock('@/os.js', () => ({
	popupMenu: (...args: unknown[]) => mocks.popupMenu(...args),
	confirm: (...args: unknown[]) => mocks.confirm(...args),
}));
vi.mock('@/preferences.js', () => ({ prefer: { s: mocks.prefer } }));
vi.mock('@/utility/reaction-picker.js', () => ({ reactionPicker: { show: (...args: unknown[]) => mocks.show(...args) } }));
vi.mock('@/server-plugins.generated.js', () => ({ serverPlugins: [] }));

import { DI } from '@/di.js';
import { confirmReaction, popupMenu, provideReactionTarget, showReactionPicker } from '@/plugin-api.js';
import type { ReactionTarget } from '@/plugin-api.js';

// プラグインが本体のメニュー・リアクションのピッカー・リアクションの部品を使う口 (#92)。
test('popupMenu opens the host menu with the items and anchor', async () => {
	const anchor = document.createElement('button');
	const items = [{ text: 'a', action: () => {} }];
	await popupMenu(items, anchor);
	expect(mocks.popupMenu).toHaveBeenCalledWith(items, anchor);
});

test('showReactionPicker opens the host picker without a note', async () => {
	const anchor = document.createElement('button');
	const chosen = vi.fn();
	await showReactionPicker(anchor, chosen);
	expect(mocks.show).toHaveBeenCalledWith(anchor, null, chosen, undefined);
});

test('provideReactionTarget provides the target to the reaction chips', () => {
	const target: ReactionTarget = { create: async () => {}, delete: async () => {}, users: async () => [] };
	let seen: ReactionTarget | null = null;
	const Child = defineComponent({ setup() { seen = inject(DI.reactionTarget, null); return () => h('i'); } });
	const Parent = defineComponent({ setup() { provideReactionTarget(target); return () => h(Child); } });
	render(Parent);
	expect(seen).toBe(target);
});

// 足のボタンからのリアクションも、本体と同じく設定に従って確かめる (#92)。
test('confirmReaction asks only when the user wants it', async () => {
	mocks.prefer.confirmOnReact = false;
	expect(await confirmReaction(':blob@.:')).toBe(true);
	expect(mocks.confirm).not.toHaveBeenCalled();
	mocks.prefer.confirmOnReact = true;
	expect(await confirmReaction(':blob@.:')).toBe(true);
	expect(mocks.confirm).toHaveBeenCalledTimes(1);
	mocks.confirm.mockResolvedValueOnce({ canceled: true });
	expect(await confirmReaction('👍')).toBe(false);
});
