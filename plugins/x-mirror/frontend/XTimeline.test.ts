/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render } from '@testing-library/vue';
import { defineComponent, h, nextTick } from 'vue';
import XTimeline from './XTimeline.vue';
import { initApi } from './api.js';
import type { XPost } from './api.js';
import { directives } from '@/directives/index.js';

vi.mock('./XNote.vue', async () => {
	const { defineComponent: dc, h: hh } = await import('vue');
	return { __esModule: true, default: dc({ props: { post: { type: Object, required: true } }, setup: p => () => hh('div', { class: 'x-note' }, (p.post as { id: string }).id) }) };
});

function post(n: number): XPost {
	return {
		id: String(n), entryId: String(n), url: '', text: '', createdAt: new Date(Date.UTC(2026, 11, 20, 0, n)).toISOString(), author: { id: '1', name: 'a', screenName: 'a' },
		photos: [], hasVideo: false, videos: [], counts: { likes: 0, reposts: 0, replies: 0, quotes: 0 }, sensitive: false, state: 'visible',
	};
}

let server: number[] = [];
let available = true;
let tell = (): void => {};
const bodies: { untilId: string; limit: number }[] = [];

beforeEach(() => {
	vi.useFakeTimers();
	server = [3, 2, 1];
	available = true;
	bodies.length = 0;
	initApi({
		fetch: (async (_path: string, init?: RequestInit) => {
			const body = JSON.parse(String(init?.body)) as { untilId: string; limit: number };
			bodies.push(body);
			const older = body.untilId === '' ? server : server.filter(n => n < Number(body.untilId));
			return new Response(JSON.stringify({ posts: older.slice(0, body.limit).map(post) }), { status: 200, headers: { 'Content-Type': 'application/json' } });
		}) as never,
		openMedia: vi.fn() as never,
		api: vi.fn() as never,
		events: {
			get available() { return available; },
			on: (type: string, listener: () => void) => {
				if (type === 'timeline') tell = listener;
				return () => { tell = () => {}; };
			},
		} as never,
	});
});
afterEach(() => {
	cleanup();
	vi.useRealTimers();
});

// スクロールの容器の中に置く。高さは無いので、位置は scrollTop と getBoundingClientRect で作る。
async function open(): Promise<{ container: HTMLElement; scroll: (top: number) => Promise<void>; ids: () => string[]; button: () => HTMLElement | null }> {
	const view = render(defineComponent({
		setup: () => () => h('div', { class: 'scroller', style: 'overflow-y: auto' }, [h(XTimeline, { settings: { scope: 'all' }, inDeck: true })]),
	}), { global: { directives } });
	await vi.advanceTimersByTimeAsync(0);
	const container = view.container.querySelector<HTMLElement>('.scroller')!;
	const rect = vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
		return { top: this === container ? 0 : -container.scrollTop } as DOMRect;
	});
	expect(rect).toBeDefined();
	return {
		container,
		scroll: async top => {
			container.scrollTop = top;
			await fireEvent.scroll(container);
			await nextTick();
		},
		ids: () => [...view.container.querySelectorAll('.x-note')].map(e => e.textContent ?? ''),
		button: () => [...view.container.querySelectorAll('button')].find(b => b.querySelector('.ti-circle-arrow-up')) ?? null,
	};
}

test('adds new posts by itself at the top of the list', async () => {
	const v = await open();
	expect(v.ids()).toEqual(['3', '2', '1']);
	server = [5, 4, 3, 2, 1];
	tell();
	await vi.advanceTimersByTimeAsync(3000);
	expect(v.ids()).toEqual(['5', '4', '3', '2', '1']);
	expect(v.button()).toBeNull();
});

test('only shows the notice while reading further down', async () => {
	const v = await open();
	await v.scroll(500);
	server = [4, 3, 2, 1];
	tell();
	await vi.advanceTimersByTimeAsync(3000);
	expect(v.ids()).toEqual(['3', '2', '1']);
	expect(v.button()).not.toBeNull();
	await fireEvent.click(v.button()!);
	expect(v.ids()).toEqual(['4', '3', '2', '1']);
	expect(v.button()).toBeNull();

	// 知らせを押さなくても、先頭まで戻れば足す。
	await v.scroll(500);
	server = [5, 4, 3, 2, 1];
	tell();
	await vi.advanceTimersByTimeAsync(12000);
	expect(v.ids()).toEqual(['4', '3', '2', '1']);
	await v.scroll(0);
	expect(v.ids()).toEqual(['5', '4', '3', '2', '1']);
});

test('shows nothing when nothing is new', async () => {
	const v = await open();
	await v.scroll(500);
	tell();
	await vi.advanceTimersByTimeAsync(3000);
	expect(bodies.length).toBe(2);
	expect(v.button()).toBeNull();
});

test('reads now and then when events do not reach this screen', async () => {
	available = false;
	const v = await open();
	server = [4, 3, 2, 1];
	await vi.advanceTimersByTimeAsync(59 * 1000);
	expect(v.ids()).toEqual(['3', '2', '1']);
	await vi.advanceTimersByTimeAsync(4000);
	expect(v.ids()).toEqual(['4', '3', '2', '1']);
});

test('stops reading once closed', async () => {
	const v = await open();
	expect(v.ids().length).toBe(3);
	tell();
	cleanup();
	tell();
	await vi.advanceTimersByTimeAsync(10 * 60 * 1000);
	expect(bodies.length).toBe(1);
});
