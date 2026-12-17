/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { describe, expect, test } from 'vitest';
import { formatPluginChartValue, pluginChartColor, pluginChartDatasets } from '@/utility/plugin-chart.js';

describe('pluginChartDatasets', () => {
	const times = ['2026-12-16T00:00:00Z', '2026-12-16T01:00:00Z', '2026-12-16T02:00:00Z'];

	test('pairs each value with its time', () => {
		const [ok] = pluginChartDatasets(times, [{ label: 'ok', data: [1, 2, 3] }], 'bar');
		expect(ok.label).toBe('ok');
		expect(ok.type).toBe('bar');
		expect(ok.data).toEqual([
			{ x: Date.parse(times[0]), y: 1 },
			{ x: Date.parse(times[1]), y: 2 },
			{ x: Date.parse(times[2]), y: 3 },
		]);
	});

	test('cuts to the shorter of times and data and keeps gaps as null', () => {
		const [line] = pluginChartDatasets(times, [{ label: 'rate', data: [10, null] }], 'line');
		expect(line.type).toBe('line');
		expect(line.data).toEqual([{ x: Date.parse(times[0]), y: 10 }, { x: Date.parse(times[1]), y: null }]);
		const [short] = pluginChartDatasets(times.slice(0, 1), [{ label: 'x', data: [1, 2, 3] }], 'bar');
		expect(short.data).toHaveLength(1);
	});

	test('drops invalid times and treats non-finite values as missing', () => {
		const [s] = pluginChartDatasets(['nope', times[1]], [{ label: 'x', data: [1, Number.POSITIVE_INFINITY] }], 'bar');
		expect(s.data).toEqual([{ x: Date.parse(times[1]), y: null }]);
	});

	test('uses the host palette unless a #rrggbb color is given', () => {
		const [a, b, c] = pluginChartDatasets(times, [
			{ label: 'a', data: [] },
			{ label: 'b', data: [], color: '#123456' },
			{ label: 'c', data: [], color: 'red' },
		], 'bar');
		expect(a.backgroundColor).toBe(pluginChartColor(0));
		expect(b.backgroundColor).toBe('#123456');
		expect(c.backgroundColor).toBe(pluginChartColor(2));
		expect(pluginChartColor(8)).toBe(pluginChartColor(0));
	});
});

describe('formatPluginChartValue', () => {
	test('rounds to two places and appends the suffix', () => {
		expect(formatPluginChartValue(12.3456, '%')).toBe('12.35%');
		expect(formatPluginChartValue(3)).toBe('3');
	});
});
