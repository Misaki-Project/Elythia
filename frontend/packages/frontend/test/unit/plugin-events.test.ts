/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { beforeEach, describe, expect, test, vi } from 'vitest';
import { launchServerPlugins } from '@/plugin-api.js';
import type { PluginHost } from '@/plugin-api.js';

const state = vi.hoisted(() => ({
	me: { id: 'u1', token: 't', username: 'u1', host: null, policies: {} } as object | null,
	realtime: true,
	connections: [] as { channel: string; params: unknown; disposed: boolean; listeners: Map<string, ((body: unknown) => void)[]> }[],
}));

vi.mock('@/i.js', async importOriginal => {
	const actual = await importOriginal<typeof import('@/i.js')>();
	return { ...actual, get $i() { return state.me; } };
});
vi.mock('@/store.js', () => ({ store: { s: { get realtimeMode() { return state.realtime; } } } }));
vi.mock('@/stream.js', () => ({
	useStream: () => ({
		useChannel(channel: string, params: unknown) {
			const c = { channel, params, disposed: false, listeners: new Map<string, ((body: unknown) => void)[]>() };
			state.connections.push(c);
			return {
				on(type: string, fn: (body: unknown) => void) { c.listeners.set(type, [...(c.listeners.get(type) ?? []), fn]); },
				off(type: string, fn: (body: unknown) => void) { c.listeners.set(type, (c.listeners.get(type) ?? []).filter(f => f !== fn)); },
				dispose() { c.disposed = true; },
			};
		},
	}),
}));

function emit(index: number, type: string, body: unknown): void {
	for (const fn of state.connections[index].listeners.get(type) ?? []) fn(body);
}

async function hostOf(name: string): Promise<PluginHost> {
	let host!: PluginHost;
	await launchServerPlugins([{ name, setup(value) { host = value; } }]);
	return host;
}

beforeEach(() => {
	state.me = { id: 'u1', token: 't', username: 'u1', host: null, policies: {} };
	state.realtime = true;
	state.connections.length = 0;
});

describe('plugin host events (#167)', () => {
	test('shares one connection per plugin and closes it with the last listener', async () => {
		const host = await hostOf('example');
		const other = await hostOf('other');
		expect(host.events.available).toBe(true);
		expect(state.connections).toHaveLength(0);

		const got: unknown[] = [];
		const listener = (body: unknown): void => { got.push(body); };
		const stopA = host.events.on('changed', listener);
		// 同じ関数を2度渡しても、片方を止めたときにもう片方が残る。
		const stopB = host.events.on('changed', listener);
		const stopOther = other.events.on('changed', () => got.push('other'));
		expect(state.connections.map(c => [c.channel, c.params])).toEqual([['plugin', { name: 'example' }], ['plugin', { name: 'other' }]]);

		emit(0, 'changed', { n: 1 });
		emit(0, 'unrelated', { n: 2 });
		expect(got).toEqual([{ n: 1 }, { n: 1 }]);
		stopA();
		stopA();
		emit(0, 'changed', { n: 3 });
		expect(got).toHaveLength(3);
		expect(state.connections[0].disposed).toBe(false);
		stopB();
		expect(state.connections[0].disposed).toBe(true);
		expect(state.connections[1].disposed).toBe(false);
		stopOther();

		// 閉じた後でもう一度聞くと、つなぎ直す。
		host.events.on('changed', listener)();
		expect(state.connections).toHaveLength(3);
	});

	test('a listener that throws does not stop the others', async () => {
		const host = await hostOf('example');
		const error = vi.spyOn(console, 'error').mockImplementation(() => {});
		const got: unknown[] = [];
		const stops = [host.events.on('changed', () => { throw new Error('boom'); }), host.events.on('changed', body => got.push(body))];
		emit(0, 'changed', 1);
		expect(got).toEqual([1]);
		expect(error).toHaveBeenCalledOnce();
		for (const stop of stops) stop();
		error.mockRestore();
	});

	test.each([
		['signed out', () => { state.me = null; }],
		['realtime mode off', () => { state.realtime = false; }],
	])('does not connect when %s', async (_why, change) => {
		change();
		const host = await hostOf('example');
		expect(host.events.available).toBe(false);
		host.events.on('changed', () => {})();
		expect(state.connections).toHaveLength(0);
	});
});
