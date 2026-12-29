/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/vue';
import XNote from './XNote.vue';
import { initApi } from './api.js';
import type { XPost } from './api.js';
import { components } from '@/components/index.js';
import { directives } from '@/directives/index.js';
import { customEmojis, customEmojisMap } from '@/custom-emojis.js';

const picker = vi.hoisted(() => ({ choose: null as ((reaction: string) => void) | null }));
const confirm = vi.hoisted(() => vi.fn(async () => ({ canceled: false })));
vi.mock('@/i.js', () => ({ $i: { id: 'me', username: 'me', host: null, policies: {} }, iAmModerator: false, iAmAdmin: false, notesCount: 0 }));
vi.mock('@/utility/misskey-api.js', () => ({ misskeyApi: async () => ({}), misskeyApiGet: async () => ({}) }));
vi.mock('@/utility/sound.js', () => ({ playMisskeySfx: vi.fn() }));
vi.mock('@/utility/reaction-picker.js', () => ({ reactionPicker: { show: (_a: unknown, _n: unknown, chosen: (r: string) => void) => { picker.choose = chosen; } } }));
vi.mock('@/os.js', async original => ({ ...await original<Record<string, unknown>>(), confirm }));

const post: XPost = {
	id: '1001', entryId: '1001', url: 'https://x.com/a/status/1001', text: 'hello', createdAt: '2026-12-20T00:00:00Z', author: { id: '1', name: 'a', screenName: 'a' },
	photos: [], hasVideo: false, videos: [], counts: { likes: 0, reposts: 0, replies: 0, quotes: 0 }, sensitive: false, state: 'visible', reactions: { counts: {}, quotes: 0 },
};
let sent: string[];
let finish: ((ok: boolean) => void)[];

beforeEach(() => {
	sent = [];
	finish = [];
	picker.choose = null;
	confirm.mockClear();
	customEmojisMap.set('misaki', { name: 'misaki' } as never);
	customEmojis.value = [{ name: 'misaki' }] as never;
	initApi({
		fetch: ((path: string, init?: RequestInit) => {
			const name = path.split('/').at(-1) ?? '';
			if (name !== 'react' && name !== 'unreact') return Promise.resolve(new Response('{}', { headers: { 'Content-Type': 'application/json' } }));
			sent.push([name, (JSON.parse(String(init?.body)) as { reaction?: string }).reaction].filter(s => s != null).join(' '));
			return new Promise<Response>(resolve => { finish.push(ok => resolve(new Response(ok ? '{}' : '{"error":{}}', { status: ok ? 200 : 500, headers: { 'Content-Type': 'application/json' } }))); });
		}) as never,
		openMedia: vi.fn() as never, api: vi.fn(async () => []) as never, events: {} as never,
	});
});
afterEach(() => cleanup());

const open = () => render(XNote, { props: { post }, global: { components, directives } });

const chips = (root: Element): HTMLElement[] => [...root.querySelectorAll<HTMLElement>('[data-testid="note-reaction"]')];

// カスタム絵文字を付けて、送り終わる前にもう1度押しても、付け替えではなく取り消しになる。
test('pressing my reaction again withdraws it without asking, even while it is being sent', async () => {
	const v = open();
	await waitFor(() => expect(v.container.querySelector('[data-testid="x-post-react"]')).toBeTruthy());
	await fireEvent.click(v.container.querySelector('[data-testid="x-post-react"]')!);
	await waitFor(() => expect(picker.choose).not.toBeNull());
	picker.choose!(':misaki:');
	await waitFor(() => expect(chips(v.container)).toHaveLength(1));
	await waitFor(() => expect(sent).toEqual(['react :misaki@.:']));

	await fireEvent.click(chips(v.container)[0]);
	expect(confirm).not.toHaveBeenCalled();
	await waitFor(() => expect(chips(v.container)).toHaveLength(0));
	// 前の送信が終わるまでは送らない (逆の順に届くと、取り消したのに残る)。
	expect(sent).toEqual(['react :misaki@.:']);
	finish[0](true);
	await waitFor(() => expect(sent).toEqual(['react :misaki@.:', 'unreact']));
	finish[1](true);
	expect(chips(v.container)).toHaveLength(0);
});

test('a failed reaction goes back', async () => {
	const v = open();
	await waitFor(() => expect(v.container.querySelector('[data-testid="x-post-react"]')).toBeTruthy());
	await fireEvent.click(v.container.querySelector('[data-testid="x-post-react"]')!);
	await waitFor(() => expect(picker.choose).not.toBeNull());
	picker.choose!(':misaki:');
	await waitFor(() => expect(sent).toHaveLength(1));
	finish[0](false);
	await waitFor(() => expect(chips(v.container)).toHaveLength(0));
});

// 付ける・取り消すを続けて送り、どちらも失敗したら、サーバーにある状態 (無し) に戻す。
test('two failures in a row go back to what the server has', async () => {
	const v = open();
	await waitFor(() => expect(v.container.querySelector('[data-testid="x-post-react"]')).toBeTruthy());
	await fireEvent.click(v.container.querySelector('[data-testid="x-post-react"]')!);
	await waitFor(() => expect(picker.choose).not.toBeNull());
	picker.choose!(':misaki:');
	await waitFor(() => expect(chips(v.container)).toHaveLength(1));
	await fireEvent.click(chips(v.container)[0]);
	await waitFor(() => expect(chips(v.container)).toHaveLength(0));
	await waitFor(() => expect(sent).toHaveLength(1));
	finish[0](false);
	await waitFor(() => expect(sent).toHaveLength(2));
	finish[1](false);
	await new Promise(r => window.setTimeout(r, 30));
	expect(chips(v.container)).toHaveLength(0);
});
