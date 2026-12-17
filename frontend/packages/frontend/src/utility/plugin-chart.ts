/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import type { ChartDataset } from 'chart.js';
import { alpha } from '@/utility/color.js';

// プラグインの時系列のグラフ (MkPluginChart) の、データから Chart.js の形への変換。
// 描画と分けて、テストで確かめられるようにする。

/** One line or bar series of a plugin chart. */
export type PluginChartSeries = {
	/** 凡例とツールチップに出す名前。プラグインが訳した文字列を渡す。 */
	label: string;
	/** times と同じ順の値。null はその時刻の値が無い (線を切る)。 */
	data: (number | null)[];
	/** CSS の色 (#rrggbb)。省くと本体のグラフと同じ順の色を使う。 */
	color?: string;
};

export type PluginChartType = 'bar' | 'line';
export type PluginChartUnit = 'minute' | 'hour' | 'day';

// 本体のグラフ (MkChart) と同じ並びの色。
const palette = ['#008FFB', '#00E396', '#FEB019', '#FF4560', '#e300db', '#fe6919', '#bde800', '#00e0e0'];

export function pluginChartColor(index: number): string {
	return palette[index % palette.length];
}

const colorPattern = /^#[0-9a-fA-F]{6}$/;

/** Turns the plugin's times and series into Chart.js datasets of {x, y} points. */
export function pluginChartDatasets(times: readonly (string | number | Date)[], series: readonly PluginChartSeries[], type: PluginChartType): ChartDataset<PluginChartType, { x: number; y: number | null }[]>[] {
	const xs = times.map(t => new Date(t).getTime());
	return series.map((s, i) => {
		// alpha() は #rrggbb しか読めないので、それ以外は本体の色にする。
		const color = s.color != null && colorPattern.test(s.color) ? s.color : pluginChartColor(i);
		const points: { x: number; y: number | null }[] = [];
		for (let j = 0; j < Math.min(xs.length, s.data.length); j++) {
			if (Number.isNaN(xs[j])) continue;
			const v = s.data[j];
			points.push({ x: xs[j], y: v == null || !Number.isFinite(v) ? null : v });
		}
		return type === 'line' ? {
			type: 'line',
			label: s.label,
			data: points,
			pointRadius: 0,
			tension: 0.3,
			borderWidth: 2,
			borderJoinStyle: 'round',
			borderColor: color,
			backgroundColor: alpha(color, 0.1),
			fill: false,
			spanGaps: false,
		} : {
			type: 'bar',
			label: s.label,
			data: points,
			borderWidth: 0,
			backgroundColor: color,
			barPercentage: 0.9,
			categoryPercentage: 0.9,
		};
	});
}

/** Formats a value for the tooltip and the y axis. */
export function formatPluginChartValue(value: number, suffix?: string): string {
	const rounded = Math.round(value * 100) / 100;
	return `${rounded.toLocaleString()}${suffix ?? ''}`;
}
