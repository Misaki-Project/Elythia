/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { defineComponent, h, provide } from 'vue';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/vue';

vi.mock('@/i.js', () => ({
	$i: { id: 'me', username: 'me', host: null, policies: {} },
	iAmModerator: false,
	iAmAdmin: false,
	notesCount: 0,
}));
const mocks = vi.hoisted(() => ({
	misskeyApi: vi.fn((..._args: unknown[]) => new Promise(() => {})),
	confirm: vi.fn(async (..._args: unknown[]) => ({ canceled: false })),
}));
const { misskeyApi, confirm } = mocks;
vi.mock('@/utility/misskey-api.js', () => ({ misskeyApi: (...args: unknown[]) => mocks.misskeyApi(...args), misskeyApiGet: (...args: unknown[]) => mocks.misskeyApi(...args) }));
vi.mock('@/utility/idb-proxy.js', () => ({ get: vi.fn(async () => undefined), set: vi.fn() }));
vi.mock('@/utility/sound.js', () => ({ playMisskeySfx: vi.fn() }));
vi.mock('@/os.js', () => ({
	confirm: (...args: unknown[]) => mocks.confirm(...args),
	popup: vi.fn(() => ({ dispose: () => {} })),
	popupMenu: vi.fn(),
	alert: vi.fn(),
}));

import { components } from '@/components/index.js';
import { directives } from '@/directives/index.js';
import { DI } from '@/di.js';
import MkReactionsViewer from '@/components/MkReactionsViewer.vue';
import type { ReactionTarget } from '@/utility/reaction-target.js';

let target: { create: ReturnType<typeof vi.fn>; delete: ReturnType<typeof vi.fn>; users: ReturnType<typeof vi.fn> };

beforeEach(() => {
	target = { create: vi.fn(async () => {}), delete: vi.fn(async () => {}), users: vi.fn(async () => []) };
	misskeyApi.mockClear();
	confirm.mockClear();
});
afterEach(() => cleanup());

function viewer(myReaction: string | null) {
	const Host = defineComponent({
		setup() {
			provide(DI.reactionTarget, target as ReactionTarget);
			return () => h(MkReactionsViewer, { noteId: 'x-1001', reactions: { '👍': 1, '🎉': 2 }, reactionEmojis: {}, myReaction });
		},
	});
	return render(Host, { global: { directives, components } });
}


// ノートではないもの (x-mirror の X のポスト) にも本体のリアクションの部品を使う (#92)。
// 送り先を provide したら、ノートの API は呼ばない。
describe('MkReactionsViewer with a reaction target', () => {
	test('a new reaction goes to the target, not to the notes API', async () => {
		const r = viewer(null);
		await waitFor(() => expect(r.container.querySelectorAll('[data-testid="note-reaction"]').length).toBe(2));
		await fireEvent.click(r.container.querySelectorAll<HTMLElement>('[data-testid="note-reaction"]')[0]);
		await waitFor(() => expect(target.create).toHaveBeenCalledTimes(1));
		expect(target.delete).not.toHaveBeenCalled();
		expect(misskeyApi).not.toHaveBeenCalled();
	});

	test('pressing my own reaction withdraws it through the target without asking', async () => {
		const r = viewer('🎉');
		await waitFor(() => expect(r.container.querySelectorAll('[data-testid="note-reaction"]').length).toBe(2));
		const mine = Array.from(r.container.querySelectorAll<HTMLElement>('[data-testid="note-reaction"]')).find(b => /reacted/.test(b.className));
		if (mine == null) throw new Error('my reaction chip is missing');
		await fireEvent.click(mine);
		await waitFor(() => expect(target.delete).toHaveBeenCalledTimes(1));
		expect(confirm).not.toHaveBeenCalled();
		expect(target.create).not.toHaveBeenCalled();
		expect(misskeyApi).not.toHaveBeenCalled();
	});

	test('pressing another reaction replaces mine: delete, then create', async () => {
		const r = viewer('🎉');
		await waitFor(() => expect(r.container.querySelectorAll('[data-testid="note-reaction"]').length).toBe(2));
		const other = Array.from(r.container.querySelectorAll<HTMLElement>('[data-testid="note-reaction"]')).find(b => !/reacted/.test(b.className));
		if (other == null) throw new Error('other chip is missing');
		await fireEvent.click(other);
		await waitFor(() => expect(target.create).toHaveBeenCalledTimes(1));
		expect(target.delete).toHaveBeenCalledTimes(1);
		expect(target.delete.mock.invocationCallOrder[0]).toBeLessThan(target.create.mock.invocationCallOrder[0]);
		expect(target.create).toHaveBeenCalledWith('👍');
		expect(confirm).toHaveBeenCalledTimes(1);
		expect(misskeyApi).not.toHaveBeenCalled();
	});
});

