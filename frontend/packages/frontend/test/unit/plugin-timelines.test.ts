/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { describe, expect, test } from 'vitest';
import { defineComponent, ref, unref } from 'vue';
import type { Ref } from 'vue';
import {
	collectTimelines,
	isPluginTimelineId,
	pluginTimelineId,
	resolvePluginTimeline,
	pluginTimelineSettingItems,
	timelineSettingOptions,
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

	// タブの「…」から設定を選ぶ (#94)。今の値に印を付け、選ぶと保存の関数を呼ぶ。
	test('builds the tab menu items of the settings', () => {
		const tl = timeline('x', {
			settings: [{ key: 'reposts', label: 'リポスト', options: [{ value: 'show', label: '表示する' }, { value: 'hide', label: '表示しない' }] }],
		});
		const set: [string, string][] = [];
		const saved = ref<Record<string, string>>({ reposts: 'hide' });
		const items = pluginTimelineSettingItems(tl, () => saved.value, (k, v) => {
			set.push([k, v]);
			saved.value = { ...saved.value, [k]: v };
		});
		expect(items).toHaveLength(1);
		const parent = items[0] as { type: string; text: string; children: { text: string; active: Ref<boolean>; action: () => void }[] };
		expect(parent.type).toBe('parent');
		expect(parent.text).toBe('リポスト');
		expect(parent.children.map(c => [c.text, unref(c.active)])).toEqual([['表示する', false], ['表示しない', true]]);
		parent.children[0].action();
		expect(set).toEqual([['reposts', 'show']]);
		// メニューを開いたまま、印が選んだ方へ移る (閉じなくても選び直せる)。
		expect(parent.children.map(c => unref(c.active))).toEqual([true, false]);
		expect(pluginTimelineSettingItems(timeline('plain'), () => undefined, () => {})).toEqual([]);
	});

	// 人によって変わる選択肢 (購読中のアカウントなど) は、開くたびに読む。
	test('reads moreOptions when the menu opens and keeps their saved values', async () => {
		let calls = 0;
		const tl = timeline('x', {
			settings: [{
				key: 'account',
				label: 'アカウント',
				options: [{ value: '', label: 'すべて' }],
				moreOptions: async () => {
					calls++;
					return [{ value: '111', label: '@alice' }, { value: '', label: 'dup' }];
				},
			}],
		});
		// 保存した値は、開くまで有るか分からないので、そのまま渡す。空はいつもの既定に戻す。
		expect(timelineSettings(tl, { account: '111' })).toEqual({ account: '111' });
		expect(timelineSettings(tl, { account: '' })).toEqual({ account: '' });
		expect(timelineSettings(tl, undefined)).toEqual({ account: '' });

		const setting = tl.settings![0];
		expect(await timelineSettingOptions(setting)).toEqual([{ value: '', label: 'すべて' }, { value: '111', label: '@alice' }]);
		const saved = ref<Record<string, string>>({ account: '111' });
		const set: [string, string][] = [];
		const items = pluginTimelineSettingItems(tl, () => saved.value, (k, v) => { set.push([k, v]); });
		expect(calls).toBe(1);
		const parent = items[0] as unknown as { children: () => Promise<{ text: string; active: Ref<boolean>; action: () => void }[]> };
		expect(typeof parent.children).toBe('function');
		const children = await parent.children();
		expect(calls).toBe(2);
		expect(children.map(c => [c.text, unref(c.active)])).toEqual([['すべて', false], ['@alice', true]]);
		children[0].action();
		expect(set).toEqual([['account', '']]);
	});

	test('falls back to the fixed options when moreOptions fails', async () => {
		const setting = { key: 'a', label: 'a', options: [{ value: '', label: 'all' }], moreOptions: () => Promise.reject(new Error('offline')) };
		expect(await timelineSettingOptions(setting)).toEqual([{ value: '', label: 'all' }]);
		expect(await timelineSettingOptions({ key: 'b', label: 'b', options: [{ value: 'x', label: 'x' }] })).toEqual([{ value: 'x', label: 'x' }]);
	});
});
