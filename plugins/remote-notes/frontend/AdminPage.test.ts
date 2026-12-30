/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/vue';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import AdminPage from './AdminPage.vue';
import { PAGE_SIZE, adminApi, describePrune, initApi } from './api.js';
import type { Run, Status } from './api.js';

const { alert, getUsers } = vi.hoisted(() => ({ alert: vi.fn(), getUsers: vi.fn() }));

vi.mock('@/plugin-api.js', () => ({
	MkA: { props: ['to'], template: '<a :href="to"><slot/></a>' },
	MkAvatar: { props: ['user'], template: '<i data-testid="avatar"/>' },
	MkButton: { props: ['disabled'], template: '<button :disabled="disabled"><slot/></button>' },
	MkLoading: { template: '<i/>' },
	MkTime: { props: ['time'], template: '<time>{{ time }}</time>' },
	MkUserName: { props: ['user'], template: '<b>{{ user.name }}</b>' },
	alert,
	getUsers,
}));

const run = (over: Partial<Run> = {}): Run => ({ startedAt: 's', finishedAt: 'f', deleted: 0, renotes: 0, skipped: 0, error: '', running: false, ...over });
const idle: Status = { countedAt: 't1', users: 2, notes: 1234, latest: run(), prune: null };
const authors = (from: number, n: number) => Array.from({ length: n }, (_, i) => ({ userId: `u${from + i}`, username: `n${from + i}`, host: 'remote.example', notes: 5000 - from - i }));

let status: Status;
let ranking: (offset: number) => unknown;
let onCount: () => void;
const calls: [string, unknown][] = [];

beforeEach(() => {
	calls.length = 0;
	status = idle;
	ranking = () => authors(0, 2);
	onCount = () => undefined;
	getUsers.mockResolvedValue([{ id: 'u0', name: 'Alice' }]);
	initApi((async (endpoint: string, params: { offset: number }) => {
		calls.push([endpoint, params]);
		if (endpoint.endsWith('/status')) return status;
		if (endpoint.endsWith('/count')) return onCount();
		return { authors: await ranking(params.offset) };
	}) as Parameters<typeof initApi>[0]);
});

afterEach(() => {
	cleanup();
	vi.useRealTimers();
	vi.clearAllMocks();
});

const rows = () => screen.findAllByTestId('remote-notes-row');

describe('ランキングの画面', () => {
	it('順位と件数を出し、管理画面の利用者のページへつなぐ', async () => {
		render(AdminPage);
		const got = await rows();
		expect(got.map(r => r.querySelector('a')!.getAttribute('href'))).toEqual(['/admin/user/u0', '/admin/user/u1']);
		expect(got[1].textContent).toContain('@n1@remote.example');
		expect(got[1].textContent).toContain('4,999');
		await waitFor(() => expect(got[0].textContent).toContain('Alice'));
		expect(got[1].querySelector('[data-testid=avatar]')).toBeNull();
		expect(window.document.body.textContent).toContain('1,234 件');
		expect(screen.queryByText('もっと見る')).toBeNull();
	});

	it('続きを読み、重なった人は二度出さない', async () => {
		ranking = offset => offset === 0 ? authors(0, PAGE_SIZE) : offset === PAGE_SIZE ? authors(PAGE_SIZE - 1, PAGE_SIZE) : authors(PAGE_SIZE * 2 - 1, 1);
		render(AdminPage);
		await fireEvent.click(await screen.findByText('もっと見る'));
		await waitFor(async () => expect(await rows()).toHaveLength(PAGE_SIZE * 2 - 1));
		await fireEvent.click(screen.getByText('もっと見る'));
		await waitFor(async () => expect(await rows()).toHaveLength(PAGE_SIZE * 2));
		expect(calls.filter(c => c[0].endsWith('/ranking')).map(c => (c[1] as { offset: number }).offset)).toEqual([0, PAGE_SIZE, PAGE_SIZE * 2]);
	});

	it('集計を始め、終わったら読み直す', async () => {
		vi.useFakeTimers({ shouldAdvanceTime: true });
		render(AdminPage);
		await rows();
		onCount = () => { status = { ...idle, latest: run({ finishedAt: null, running: true }) }; };
		await fireEvent.click(screen.getByTestId('remote-notes-count'));
		await waitFor(() => expect(screen.getByTestId('remote-notes-count').textContent).toBe('集計中'));
		expect(screen.getByTestId('remote-notes-count').hasAttribute('disabled')).toBe(true);
		status = { ...idle, countedAt: 't2' };
		ranking = () => authors(5, 1);
		await vi.advanceTimersByTimeAsync(5000);
		await waitFor(async () => expect(await rows()).toHaveLength(1));
		expect(screen.getByTestId('remote-notes-count').textContent).toBe('今すぐ集計');
		// 終わったら確認をやめる。
		const n = calls.length;
		await vi.advanceTimersByTimeAsync(20000);
		expect(calls).toHaveLength(n);
	});

	it('失敗を伝える', async () => {
		ranking = () => Promise.reject(new Error('x'));
		status = { ...idle, latest: run({ error: 'boom' }), prune: run({ skipped: 3 }) };
		render(AdminPage);
		await screen.findByText('読み込めませんでした');
		expect(screen.getByTestId('remote-notes-status').textContent).toContain('boom');
		expect(screen.getByTestId('remote-notes-status').textContent).toContain('3 人は');
		onCount = () => { throw new Error('x'); };
		await fireEvent.click(screen.getByTestId('remote-notes-count'));
		await waitFor(() => expect(alert).toHaveBeenCalledWith(expect.objectContaining({ type: 'error' })));
	});
});

describe('describePrune', () => {
	it('結果を1行で書く', () => {
		expect(describePrune(null)).toBe('まだ実行していません');
		expect(describePrune(run({ deleted: 1200 }))).toBe('1,200 件のノートを削除');
		expect(describePrune(run({ deleted: 2, renotes: 1 }))).toBe('2 件のノートを削除(ほかにリノート 1 件)');
		expect(describePrune(run({ finishedAt: null, running: true, deleted: 2 }))).toBe('実行中。ここまでに2 件のノートを削除');
		expect(describePrune(run({ finishedAt: null }))).toBe('途中で止まりました。ここまでに0 件のノートを削除');
	});
});

it('準備の前に呼ぶとエラーにする', async () => {
	initApi(null as never);
	await expect(adminApi('status')).rejects.toThrow('not initialized');
});
