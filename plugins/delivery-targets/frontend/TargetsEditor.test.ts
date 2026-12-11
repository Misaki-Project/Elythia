/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

// 指定の画面のプリセットの欄 (#69): 件数の表示、上限での保存の停止、上限を
// 超えたときの注意、上限0で欄ごと出さないこと。

import { afterEach, describe, expect, test, vi } from 'vitest';
import { cleanup, render } from '@testing-library/vue';
import { nextTick } from 'vue';
import TargetsEditor from './TargetsEditor.vue';
import { messages } from './messages.js';
import type { PresetList } from './host.js';

const state = vi.hoisted(() => ({ presets: null as PresetList | null }));

vi.mock('./host.js', async importOriginal => ({
	...await importOriginal<typeof import('./host.js')>(),
	listPresets: async () => state.presets,
	followerHosts: async () => ({ hosts: [], truncated: false }),
	searchServers: async () => [],
}));

afterEach(() => {
	cleanup();
});

function preset(id: string, selectable = true) {
	return { id, name: `P${id}`, mode: 'include' as const, hosts: ['a.example'], selectable };
}

async function mount(presets: PresetList | null) {
	state.presets = presets;
	const view = render(TargetsEditor, {
		props: { modelValue: null },
		global: { stubs: { MkSelect: true, MkInput: true, MkLoading: true } },
	});
	for (let i = 0; i < 3; i++) await nextTick();
	return view;
}

describe('delivery-targets editor presets', () => {
	test('shows the count against the limit, and lets you save below it', async () => {
		const view = await mount({ presets: [preset('1')], limit: 5 });
		expect(view.getByTestId('delivery-targets-preset-count').textContent?.replace(/\s+/g, ' ').trim()).toBe(`${messages.presetCountLabel.trim()} 1 / ${messages.presetCountUnit(5)}`);
		expect(view.getByTestId('delivery-targets-preset-count-value').className).toBe('');
		expect((view.getByTestId('delivery-targets-preset-save') as HTMLButtonElement).disabled).toBe(false);
		expect(view.queryByTestId('delivery-targets-preset-over-limit')).toBeNull();
	});

	test('at the limit, the save button stops and the count turns red', async () => {
		const view = await mount({ presets: [preset('1'), preset('2')], limit: 2 });
		expect((view.getByTestId('delivery-targets-preset-save') as HTMLButtonElement).disabled).toBe(true);
		expect(view.getByTestId('delivery-targets-preset-count-value').className).not.toBe('');
		expect(view.queryByTestId('delivery-targets-preset-over-limit')).toBeNull();
	});

	test('at the limit, the selected preset can still be overwritten', async () => {
		const view = await mount({ presets: [preset('1'), preset('2')], limit: 2 });
		const select = view.container.querySelector('[data-testid=delivery-targets-preset]') as HTMLElement & { __vueParentComponent?: { emit: (ev: string, v: unknown) => void } };
		select.__vueParentComponent!.emit('update:modelValue', '1');
		await nextTick();
		expect((view.getByTestId('delivery-targets-preset-save') as HTMLButtonElement).disabled).toBe(false);
	});

	test('over the limit, it also says that some cannot be selected', async () => {
		const view = await mount({ presets: [preset('1'), preset('2', false)], limit: 1 });
		expect((view.getByTestId('delivery-targets-preset-save') as HTMLButtonElement).disabled).toBe(true);
		expect(view.getByTestId('delivery-targets-preset-count-value').className).not.toBe('');
		expect(view.getByTestId('delivery-targets-preset-over-limit').textContent).toBe(messages.presetOverLimitWarning);
	});

	test('with a limit of 0, the presets are not shown at all', async () => {
		const view = await mount({ presets: [preset('1', false)], limit: 0 });
		expect(view.queryByTestId('delivery-targets-presets')).toBeNull();
		expect(view.queryByTestId('delivery-targets-preset-count')).toBeNull();
		expect(view.queryByTestId('delivery-targets-preset-over-limit')).toBeNull();
	});

	test('when the presets cannot be read, only the error is shown', async () => {
		const view = await mount(null);
		expect(view.queryByTestId('delivery-targets-presets')).toBeNull();
		expect(view.getByTestId('delivery-targets-preset-message').textContent).toBe(messages.presetsFailed);
	});
});

describe('delivery-targets editor server rows', () => {
	test('every row has the second line, so the rows are of the same height', async () => {
		state.presets = { presets: [], limit: 5 };
		const view = render(TargetsEditor, {
			props: { modelValue: { mode: 'include', hosts: ['z.example'] } },
			global: { stubs: { MkSelect: true, MkInput: true, MkLoading: true } },
		});
		for (let i = 0; i < 3; i++) await nextTick();
		const rows = view.getAllByTestId('delivery-targets-server');
		expect(rows).toHaveLength(1);
		expect(rows[0].textContent).toContain(messages.noFollowers);
	});
});
