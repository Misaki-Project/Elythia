<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!--
	プラグインの時系列のグラフ。本体の管理画面のグラフと同じ Chart.js の設定
	(テーマの色、ツールチップ、縦線、凡例) で描く。文言はプラグインが渡す。
-->
<template>
<div>
	<div :style="{ height: `${height}px` }">
		<canvas ref="chartEl"></canvas>
	</div>
	<MkChartLegend v-if="legend" ref="legendEl" style="margin-top: 8px;"/>
</div>
</template>

<script lang="ts" setup>
import { onMounted, onUnmounted, useTemplateRef, watch } from 'vue';
import { Chart } from 'chart.js';
import type { PluginChartSeries, PluginChartType, PluginChartUnit } from '@/utility/plugin-chart.js';
import MkChartLegend from '@/components/MkChartLegend.vue';
import { useChartTooltip } from '@/composables/use-chart-tooltip.js';
import { chartLegend } from '@/utility/chart-legend.js';
import { chartVLine } from '@/utility/chart-vline.js';
import { initChart } from '@/utility/init-chart.js';
import { formatPluginChartValue, pluginChartDatasets } from '@/utility/plugin-chart.js';
import { store } from '@/store.js';

initChart();

const props = withDefaults(defineProps<{
	/** 各値の時刻 (区間の始まり)。series の data と同じ順に並べる。 */
	times: (string | number | Date)[];
	series: PluginChartSeries[];
	/** 目盛りの単位。 */
	unit: PluginChartUnit;
	type?: PluginChartType;
	/** 系列を積み上げるか。棒グラフで内訳を見せるときに使う。 */
	stacked?: boolean;
	/** 縦軸の上限 (割合なら 100)。省くとデータに合わせる。 */
	yMax?: number;
	/** 値の後に付ける文字 (割合なら '%')。 */
	ySuffix?: string;
	/** 凡例を出すか。押すとその系列を隠す。 */
	legend?: boolean;
	height?: number;
}>(), {
	type: 'bar',
	stacked: false,
	yMax: undefined,
	ySuffix: undefined,
	legend: true,
	height: 200,
});

const chartEl = useTemplateRef('chartEl');
const legendEl = useTemplateRef('legendEl');
const { handler: externalTooltipHandler } = useChartTooltip();

let chartInstance: Chart | null = null;

const displayFormats = {
	minute: 'HH:mm',
	hour: 'M/d HH:mm',
	day: 'M/d',
};

function render(): void {
	if (chartEl.value == null) return;
	chartInstance?.destroy();
	const vLineColor = store.s.darkMode ? 'rgba(255, 255, 255, 0.2)' : 'rgba(0, 0, 0, 0.2)';
	chartInstance = new Chart(chartEl.value, {
		type: props.type,
		data: { datasets: pluginChartDatasets(props.times, props.series, props.type) },
		options: {
			maintainAspectRatio: false,
			animation: false,
			layout: { padding: { left: 0, right: 8, top: 0, bottom: 0 } },
			scales: {
				x: {
					type: 'time',
					stacked: props.stacked,
					offset: props.type === 'bar',
					time: { unit: props.unit, displayFormats, tooltipFormat: props.unit === 'day' ? 'yyyy/M/d' : 'yyyy/M/d HH:mm' },
					ticks: { maxRotation: 0, autoSkipPadding: 16 },
				},
				y: {
					position: 'left',
					stacked: props.stacked,
					min: 0,
					max: props.yMax,
					ticks: {
						callback: value => formatPluginChartValue(Number(value), props.ySuffix),
					},
				},
			},
			interaction: { intersect: false, mode: 'index' },
			plugins: {
				legend: { display: false },
				tooltip: {
					enabled: false,
					mode: 'index',
					animation: { duration: 0 },
					external: externalTooltipHandler,
					callbacks: {
						label: item => `${item.dataset.label}: ${formatPluginChartValue(Number(item.parsed.y), props.ySuffix)}`,
					},
				},
			},
		},
		plugins: [chartVLine(vLineColor), ...(props.legend && legendEl.value ? [chartLegend(legendEl.value)] : [])],
	});
}

// 期間を切り替えると時刻の並びも変わるので、作り直す。
watch(() => [props.times, props.series, props.type, props.stacked, props.unit, props.yMax, props.ySuffix], render, { deep: true });

onMounted(render);

onUnmounted(() => {
	chartInstance?.destroy();
	chartInstance = null;
});
</script>
