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
	toast: vi.fn((..._args: unknown[]) => {}),
	alert: vi.fn(async (..._args: unknown[]) => {}),
	post: vi.fn(async (..._args: unknown[]) => {}),
	confirm: vi.fn(async (..._args: unknown[]) => ({ canceled: false })),
	prefer: { rememberNoteVisibility: false, defaultNoteVisibility: 'home', defaultNoteLocalOnly: true, enablePullToRefresh: true, enableInfiniteScroll: false, confirmOnReact: false } as Record<string, unknown>,
	store: { visibility: 'followers', localOnly: false } as Record<string, unknown>,
}));
vi.mock('@/os.js', () => ({
	popupMenu: (...args: unknown[]) => mocks.popupMenu(...args),
	toast: (...args: unknown[]) => mocks.toast(...args),
	alert: (...args: unknown[]) => mocks.alert(...args),
	post: (...args: unknown[]) => mocks.post(...args),
	confirm: (...args: unknown[]) => mocks.confirm(...args),
}));
vi.mock('@/preferences.js', () => ({ prefer: { s: mocks.prefer } }));
vi.mock('@/store.js', () => ({ store: { s: mocks.store } }));
vi.mock('@/utility/reaction-picker.js', () => ({ reactionPicker: { show: (...args: unknown[]) => mocks.show(...args) } }));
vi.mock('@/server-plugins.generated.js', () => ({ serverPlugins: [] }));

import { DI } from '@/di.js';
import { alert, confirmReaction, openPostForm, popupMenu, provideReactionTarget, renoteVisibility, showReactionPicker, timelinePreferences, toast } from '@/plugin-api.js';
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

// リノートの公開範囲は、本体のリノートと同じく設定と元の公開範囲の狭い方 (#93)。
test('renoteVisibility follows the default or the remembered visibility', async () => {
	mocks.prefer.rememberNoteVisibility = false;
	expect(await renoteVisibility('public')).toEqual({ visibility: 'home', localOnly: true });
	expect(await renoteVisibility('followers')).toEqual({ visibility: 'followers', localOnly: true });
	mocks.prefer.rememberNoteVisibility = true;
	expect(await renoteVisibility()).toEqual({ visibility: 'followers', localOnly: false });
});

test('toast, alert and openPostForm use the host dialogs', async () => {
	await toast('リノートしました');
	expect(mocks.toast).toHaveBeenCalledWith('リノートしました');
	await alert({ type: 'error', text: 'x' });
	expect(mocks.alert).toHaveBeenCalledWith({ type: 'error', text: 'x' });
	await openPostForm({ initialText: 'https://x.com/a/status/1' });
	expect(mocks.post).toHaveBeenCalledWith({ initialText: 'https://x.com/a/status/1' });
});

// プラグインのタイムラインも、本体のタイムラインと同じ設定に従う (#94)。
test('timelinePreferences reads the pull-to-refresh and infinite scroll settings', () => {
	const prefs = timelinePreferences();
	expect(prefs.pullToRefresh.value).toBe(true);
	expect(prefs.infiniteScroll.value).toBe(false);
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
