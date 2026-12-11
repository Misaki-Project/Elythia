/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { describe, expect, test } from 'vitest';
import { defineComponent } from 'vue';
import {
	collectTimelines,
	isPluginTimelineId,
	pluginTimelineId,
	resolvePluginTimeline,
	timelineSettings,
} from '@/plugin-api.js';
import type { PluginDefinition, PluginTimeline } from '@/plugin-api.js';

const Dummy = defineComponent({ render: () => null });
const me = { id: 'u1', username: 'alice', host: null };

function timeline(key: string, extra: Partial<PluginTimeline> = {}): PluginTimeline {
	return { key, title: key, icon: 'ti ti-x', component: Dummy, ...extra };
}

function plugin(name: string, timelines: PluginTimeline[]): PluginDefinition {
	return { name, timelines, setup: () => undefined };
}

describe('plugin timelines (#75)', () => {
	test('collects timelines in plugin name order with namespaced ids', () => {
		const got = collectTimelines([
			plugin('zeta', [timeline('main')]),
			plugin('alpha', [timeline('one'), timeline('two')]),
		], me);
		expect(got.map(tl => tl.id)).toEqual(['plugin:alpha:one', 'plugin:alpha:two', 'plugin:zeta:main']);
		expect(got[0].plugin).toBe('alpha');
	});

	test('drops invalid and duplicate keys', () => {
		const got = collectTimelines([plugin('p', [timeline('ok'), timeline('Bad Key'), timeline('ok'), timeline('')])], me);
		expect(got.map(tl => tl.id)).toEqual(['plugin:p:ok']);
	});

	test('shows timelines only to signed-in users unless available says otherwise', () => {
		const plugins = [plugin('p', [timeline('members'), timeline('public', { available: () => true }), timeline('never', { available: () => false })])];
		expect(collectTimelines(plugins, null).map(tl => tl.key)).toEqual(['public']);
		expect(collectTimelines(plugins, me).map(tl => tl.key)).toEqual(['members', 'public']);
	});

	test('resolves a saved id only while the timeline is still offered', () => {
		const plugins = [plugin('x-mirror', [timeline('x')])];
		expect(resolvePluginTimeline(plugins, me, 'plugin:x-mirror:x')?.key).toBe('x');
		expect(resolvePluginTimeline(plugins, me, 'plugin:gone:x')).toBeNull();
		expect(resolvePluginTimeline(plugins, null, 'plugin:x-mirror:x')).toBeNull();
		expect(resolvePluginTimeline(plugins, me, 'home')).toBeNull();
	});

	test('recognizes plugin ids', () => {
		expect(pluginTimelineId('a', 'b')).toBe('plugin:a:b');
		expect(isPluginTimelineId('plugin:a:b')).toBe(true);
		expect(isPluginTimelineId('list:abc')).toBe(false);
	});

	test('fills defaults and drops values the timeline no longer offers', () => {
		const tl = timeline('x', {
			settings: [
				{ key: 'scope', label: 'scope', options: [{ value: 'subscribed', label: 's' }, { value: 'all', label: 'a' }] },
				{ key: 'media', label: 'media', options: [{ value: 'any', label: 'any' }, { value: 'only', label: 'only' }], default: 'only' },
			],
		});
		expect(timelineSettings(tl, undefined)).toEqual({ scope: 'subscribed', media: 'only' });
		expect(timelineSettings(tl, { scope: 'all', media: 'removed', extra: 'x' })).toEqual({ scope: 'all', media: 'only' });
		expect(timelineSettings(timeline('plain'), { scope: 'all' })).toEqual({});
	});
});
