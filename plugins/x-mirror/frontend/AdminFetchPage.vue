<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!-- 取得の記録 (#138): 取得先ごとの回数とエラーのグラフと、エラーの履歴。 -->
<template>
<div class="_spacer" style="--MI_SPACER-w: 900px;">
	<div class="_gaps" data-testid="x-admin-fetches">
		<MkSelect v-model="range" :items="rangeItems" data-testid="x-admin-fetches-range">
			<template #label>期間</template>
		</MkSelect>
		<div v-if="countsError" :class="$style.err">{{ countsError }}</div>
		<MkLoading v-else-if="counts == null"/>
		<template v-else>
			<MkFolder :defaultOpen="true" data-testid="x-admin-fetches-requests">
				<template #label>取得の回数</template>
				<template #suffix>{{ total('requests') }} 回</template>
				<MkPluginChart :times="counts.times" :series="requestSeries" :unit="unit" stacked/>
			</MkFolder>
			<MkFolder :defaultOpen="true" data-testid="x-admin-fetches-errors">
				<template #label>エラーの数</template>
				<template #suffix>{{ total('errors') }} 回</template>
				<MkPluginChart :times="counts.times" :series="errorSeries" :unit="unit" stacked/>
			</MkFolder>
		</template>

		<MkSelect v-model="source" :items="sourceItems" data-testid="x-admin-fetches-source">
			<template #label>エラーの履歴(7日分)</template>
		</MkSelect>
		<MkLoading v-if="errors == null"/>
		<div v-else-if="errors.length === 0 && errorsError == null" :class="$style.muted">エラーはありません。</div>
		<ul v-else-if="errors.length > 0" :class="['_panel', $style.list]">
			<li v-for="e in errors" :key="e.id" :class="$style.row" data-testid="x-admin-fetches-error">
				<div :class="$style.main">
					<b>{{ classLabel(e.class) }}</b>
					<span :class="$style.muted"><MkTime :time="e.at" mode="detail"/></span>
				</div>
				<div :class="$style.muted">{{ sourceLabels[e.source] }} / {{ kindLabel(e.kind) }}: {{ e.target }}</div>
				<div :class="[$style.muted, $style.detail]">{{ e.detail }}</div>
			</li>
		</ul>
		<div v-if="errorsError" :class="$style.err">{{ errorsError }}</div>
		<MkButton v-if="more" v-appear="prefs.infiniteScroll.value ? loadMore : null" :class="$style.more" :disabled="loading" @click="loadMore">もっと見る</MkButton>
	</div>
</div>
</template>

<script lang="ts" setup>
import { computed, ref, watch } from 'vue';
import { api } from './api.js';
import { classLabel, kindLabel, rangeItems, sourceLabels, sourceSeries } from './fetches.js';
import type { FetchCounts, FetchError, FetchRange, FetchSource } from './fetches.js';
import { MkButton, MkFolder, MkLoading, MkPluginChart, MkSelect, MkTime, timelinePreferences } from '@/plugin-api.js';

const pageSize = 30;
const sourceItems: { value: FetchSource | ''; label: string }[] = [
	{ value: '', label: 'すべての取得先' },
	{ value: 'fxtwitter', label: sourceLabels.fxtwitter },
	{ value: 'xapi', label: sourceLabels.xapi },
];

const prefs = timelinePreferences();

// --- グラフ ---

const range = ref<FetchRange>('24h');
const counts = ref<FetchCounts | null>(null);
const countsError = ref<string | null>(null);
const unit = computed(() => rangeItems.find(r => r.value === range.value)!.unit);
const requestSeries = computed(() => counts.value == null ? [] : sourceSeries(counts.value, 'requests'));
const errorSeries = computed(() => counts.value == null ? [] : sourceSeries(counts.value, 'errors'));

function total(key: 'requests' | 'errors'): number {
	return Object.values(counts.value?.sources ?? {}).flatMap(s => s[key]).reduce((a, b) => a + b, 0);
}

async function loadCounts(): Promise<void> {
	const mine = range.value;
	counts.value = null;
	countsError.value = null;
	try {
		// 1日ごとの棒を、見ている人の時間帯の0時で区切る。
		const got = await api<FetchCounts>('admin/fetch-counts', { range: mine, utcOffsetMinutes: -new Date().getTimezoneOffset() });
		if (mine === range.value) counts.value = got;
	} catch {
		if (mine === range.value) countsError.value = '読み込めませんでした';
	}
}

watch(range, () => { void loadCounts(); }, { immediate: true });

// --- エラーの履歴 ---

const source = ref<FetchSource | ''>('');
const errors = ref<FetchError[] | null>(null);
const errorsError = ref<string | null>(null);
const more = ref(false);
const loading = ref(false);
// 取得先を選び直したら、読み込み中の古い結果を捨てる。
let generation = 0;

async function loadErrors(reset: boolean): Promise<void> {
	if (loading.value && !reset) return;
	const mine = reset ? ++generation : generation;
	loading.value = true;
	errorsError.value = null;
	if (reset) {
		errors.value = null;
		more.value = false;
	}
	try {
		const got = await api<{ errors: FetchError[] }>('admin/fetch-errors', { source: source.value, untilId: errors.value?.at(-1)?.id ?? 0 });
		if (mine !== generation) return;
		errors.value = [...errors.value ?? [], ...got.errors];
		more.value = got.errors.length === pageSize;
	} catch {
		if (mine !== generation) return;
		errors.value ??= [];
		errorsError.value = '読み込めませんでした';
	} finally {
		if (mine === generation) loading.value = false;
	}
}

function loadMore(): void {
	void loadErrors(false);
}

watch(source, () => { void loadErrors(true); }, { immediate: true });
</script>

<style lang="scss" module>
.muted {
	color: var(--MI_THEME-fgTransparentWeak);
	font-size: 0.9em;
}

.err {
	color: var(--MI_THEME-error);
	font-size: 0.9em;
}

.list {
	margin: 0;
	padding: 0 16px;
	list-style: none;
}

.row {
	padding: 10px 0;

	& + & {
		border-top: solid 1px var(--MI_THEME-divider);
	}
}

.main {
	display: flex;
	justify-content: space-between;
	gap: 8px;
	flex-wrap: wrap;
}

.detail {
	overflow-wrap: anywhere;
}

.more {
	margin: 0 auto;
}
</style>
