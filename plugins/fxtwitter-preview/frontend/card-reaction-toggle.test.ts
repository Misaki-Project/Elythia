/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/vue';
import FxPreview from './FxPreview.vue';
import { initApi } from './api.js';
import { _resetXMirrorLinksForTest } from './x-mirror-links.js';
import type { PreviewResponse } from './api.js';
import type { PluginHost, PreviewContext, PreviewInput } from '@/plugin-api.js';
import { components } from '@/components/index.js';
import { directives } from '@/directives/index.js';
import { customEmojis, customEmojisMap } from '@/custom-emojis.js';

vi.mock('@/server-plugins.generated.js', () => ({ serverPlugins: [] }));

const picker = vi.hoisted(() => ({ choose: null as ((reaction: string) => void) | null }));
const confirm = vi.hoisted(() => vi.fn(async () => ({ canceled: false })));
vi.mock('@/i.js', () => ({ $i: { id: 'me', username: 'me', host: null, policies: {} }, iAmModerator: false, iAmAdmin: false, notesCount: 0 }));
vi.mock('@/utility/misskey-api.js', () => ({ misskeyApi: async () => ({}), misskeyApiGet: async () => ({}) }));
vi.mock('@/utility/sound.js', () => ({ playMisskeySfx: vi.fn() }));
vi.mock('@/utility/reaction-picker.js', () => ({ reactionPicker: { show: (_a: unknown, _n: unknown, chosen: (r: string) => void) => { picker.choose = chosen; } } }));
vi.mock('@/os.js', async original => ({ ...await original<Record<string, unknown>>(), confirm }));

const input = { kind: 'url', href: 'https://x.com/alice/status/1234567890' } satisfies PreviewInput;
const context: PreviewContext = { detail: true, revealed: true, active: true, inViewport: true, source: { kind: 'note', noteId: 'note-1' } };
const data = {
	state: 'ready',
	post: {
		id: '1234567890', url: input.href, text: 'hello', createdAt: '2026-12-01T00:00:00Z',
		author: { name: 'Alice', screenName: 'alice', profileUrl: 'https://x.com/alice' },
		likes: 0, reposts: 0, quotes: 0, replies: 0, images: [], hasVideo: false,
	},
} as unknown as PreviewResponse;
let sent: string[];
let finish: ((ok: boolean) => void)[];

beforeEach(() => {
	_resetXMirrorLinksForTest();
	sent = [];
	finish = [];
	picker.choose = null;
	confirm.mockClear();
	customEmojisMap.set('misaki', { name: 'misaki' } as never);
	customEmojis.value = [{ name: 'misaki' }] as never;
	initApi(((path: string, params: Record<string, unknown> = {}) => {
		if (path === 'plugin/x-mirror/me') return Promise.resolve({ policy: { post: true, profile: true } });
		if (path === 'plugin/x-mirror/reactions/summary') return Promise.resolve({ posts: {} });
		sent.push([path.split('/').at(-1), params.reaction].filter(s => s != null).join(' '));
		return new Promise<unknown>((resolve, reject) => { finish.push(ok => { if (ok) resolve(undefined); else reject(new Error('failed')); }); });
	}) as PluginHost['api'], async () => new Response(null, { status: 404 }));
});
afterEach(() => cleanup());

const open = () => render(FxPreview, { props: { input, data, context }, global: { components, directives } });

const chips = (root: Element): HTMLElement[] => [...root.querySelectorAll<HTMLElement>('[data-testid="note-reaction"]')];

// カスタム絵文字を付けて、送り終わる前にもう1度押しても、付け替えではなく取り消しになる。
test('pressing my reaction again withdraws it without asking, even while it is being sent', async () => {
	const v = open();
	await waitFor(() => expect(v.container.querySelector('[data-fx-react]')).toBeTruthy());
	await fireEvent.click(v.container.querySelector('[data-fx-react]')!);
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
	await waitFor(() => expect(v.container.querySelector('[data-fx-react]')).toBeTruthy());
	await fireEvent.click(v.container.querySelector('[data-fx-react]')!);
	await waitFor(() => expect(picker.choose).not.toBeNull());
	picker.choose!(':misaki:');
	await waitFor(() => expect(sent).toHaveLength(1));
	finish[0](false);
	await waitFor(() => expect(chips(v.container)).toHaveLength(0));
});

// 付ける・取り消すを続けて送り、どちらも失敗したら、サーバーにある状態 (無し) に戻す。
test('two failures in a row go back to what the server has', async () => {
	const v = open();
	await waitFor(() => expect(v.container.querySelector('[data-fx-react]')).toBeTruthy());
	await fireEvent.click(v.container.querySelector('[data-fx-react]')!);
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
