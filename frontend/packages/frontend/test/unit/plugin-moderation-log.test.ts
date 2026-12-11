/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { describe, expect, it } from 'vitest';
import { describePluginModerationLog } from '@/plugin-api.js';
import type { PluginDefinition } from '@/plugin-api.js';

const plugin = (name: string, labels?: Record<string, string>): PluginDefinition => ({ name, moderationLogActions: labels, setup: () => {} });

describe('describePluginModerationLog', () => {
	const plugins = [
		plugin('x-mirror', { blockAccount: 'Xアカウントの取得を停止' }),
		plugin('other', { blockAccount: '別のプラグインの表示名' }),
	];

	it('uses the label the plugin itself declared', () => {
		expect(describePluginModerationLog(plugins, { plugin: 'x-mirror', action: 'blockAccount', target: '@alice', reason: '申し立て', details: { purge: true } }))
			.toEqual({ plugin: 'x-mirror', action: 'Xアカウントの取得を停止', target: '@alice', reason: '申し立て', details: { purge: true }, preview: null });
	});

	it('falls back to the raw action when there is no label or the plugin is gone', () => {
		expect(describePluginModerationLog(plugins, { plugin: 'x-mirror', action: 'unknownAction' }).action).toBe('unknownAction');
		expect(describePluginModerationLog(plugins, { plugin: 'removed', action: 'blockAccount' })).toEqual({ plugin: 'removed', action: 'blockAccount', target: '', reason: '', details: {}, preview: null });
	});

	it('does not take labels from the prototype or from other types', () => {
		expect(describePluginModerationLog(plugins, { plugin: 'x-mirror', action: 'toString' }).action).toBe('toString');
		expect(describePluginModerationLog(plugins, { plugin: 1, action: null, target: {}, reason: 2, details: [1] })).toEqual({ plugin: '', action: '', target: '', reason: '', details: {}, preview: null });
		expect(describePluginModerationLog(plugins, null)).toEqual({ plugin: '', action: '', target: '', reason: '', details: {}, preview: null });
	});
	it('reads the preview of the target post', () => {
		const preview = (p: unknown) => describePluginModerationLog(plugins, { plugin: 'x-mirror', action: 'hidePost', preview: p }).preview;
		expect(preview({ text: '本文の冒頭', truncated: true, mediaCount: 3 })).toEqual({ text: '本文の冒頭', truncated: true, mediaCount: 3 });
		expect(preview({ text: '', truncated: false, mediaCount: 0 })).toEqual({ text: '', truncated: false, mediaCount: 0 });
		// 件数が書かれていない (プラグインが知らない) ときは null。0 と区別する。
		expect(preview({ text: '本文' })).toEqual({ text: '本文', truncated: false, mediaCount: null });
		expect(preview({ text: 1, truncated: 'yes', mediaCount: -1 })).toEqual({ text: '', truncated: false, mediaCount: null });
		expect(preview({ mediaCount: 1.5 })?.mediaCount).toBeNull();
		expect(preview({ mediaCount: '2' })?.mediaCount).toBeNull();
		expect(preview([1])).toBeNull();
		expect(preview('text')).toBeNull();
	});
});
