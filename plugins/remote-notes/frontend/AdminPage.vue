<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!-- リモートの利用者のノート数ランキングと、1日1回の整理の結果。 -->
<template>
<div class="_spacer" style="--MI_SPACER-w: 700px;">
	<div class="_gaps">
		<div v-if="statusError" :class="$style.err">{{ statusError }}</div>
		<MkLoading v-else-if="status == null"/>
		<div v-else :class="['_panel', '_gaps_s', $style.status]" data-testid="remote-notes-status">
			<div>
				<b>前回の整理</b>
				<span v-if="status.prune" :class="$style.muted"> (<MkTime :time="status.prune.startedAt" mode="detail"/>)</span>
				<div>{{ describePrune(status.prune) }}</div>
				<div v-if="status.prune && status.prune.skipped > 0" :class="$style.err">{{ count(status.prune.skipped) }} 人は、ロールポリシーを確かめられないため整理していません。</div>
			</div>
			<div v-if="status.latest && status.latest.error" :class="$style.err">直前の処理でエラーが起きました: {{ status.latest.error }}</div>
			<div :class="$style.muted">毎日4時30分(サーバーの時間帯)に整理して数え直します。消すまでの日数は、ロールポリシーの「リモートのノートを消すまでの日数」で決めます。0の利用者のノートは消しません。</div>
		</div>

		<div v-if="status" :class="$style.head">
			<div>
				<b>ノート数ランキング</b>
				<div :class="$style.muted">
					<template v-if="status.countedAt">{{ count(status.users) }} 人・{{ count(status.notes) }} 件 (<MkTime :time="status.countedAt" mode="detail"/> に集計)</template>
					<template v-else>まだ集計していません</template>
				</div>
			</div>
			<MkButton small :disabled="starting || running" data-testid="remote-notes-count" @click="recount">{{ running ? '集計中' : '今すぐ集計' }}</MkButton>
		</div>
		<MkLoading v-if="rows == null"/>
		<ol v-else-if="rows.length > 0" :class="['_panel', $style.list]">
			<li v-for="(row, i) in rows" :key="row.userId" data-testid="remote-notes-row">
				<MkA :to="`/admin/user/${row.userId}`" :class="$style.row">
					<span :class="$style.rank">{{ i + 1 }}</span>
					<MkAvatar v-if="users.get(row.userId)" :user="users.get(row.userId)!" :class="$style.avatar"/>
					<span v-else :class="$style.avatar"></span>
					<span :class="$style.name">
						<MkUserName v-if="users.get(row.userId)" :user="users.get(row.userId)!"/>
						<span :class="$style.muted">@{{ row.username }}@{{ row.host }}</span>
					</span>
					<b>{{ count(row.notes) }}</b>
				</MkA>
			</li>
		</ol>
		<div v-if="rowsError" :class="$style.err">{{ rowsError }}</div>
		<MkButton v-if="more" :class="$style.more" :disabled="loading" @click="load(false)">もっと見る</MkButton>
	</div>
</div>
</template>

<script lang="ts" setup>
import { computed, onUnmounted, ref, shallowRef } from 'vue';
import { PAGE_SIZE, adminApi, count, describePrune } from './api.js';
import type { Author, Status } from './api.js';
import type { PluginUser } from '@/plugin-api.js';
import { MkA, MkAvatar, MkButton, MkLoading, MkTime, MkUserName, alert, getUsers } from '@/plugin-api.js';

const pollInterval = 5000;

// --- 整理と集計の状態 ---

const status = ref<Status | null>(null);
const statusError = ref<string | null>(null);
const starting = ref(false);
const running = computed(() => status.value?.latest?.running === true);
let timer: number | null = null;
let closed = false;

async function loadStatus(): Promise<void> {
	const before = status.value?.countedAt;
	try {
		status.value = await adminApi<Status>('status');
		statusError.value = null;
	} catch {
		// 出せているものは残し、次の確認で直るのを待つ。
		if (status.value == null) statusError.value = '読み込めませんでした';
	}
	if (closed) return;
	// 集計が終わったら、一覧を読み直す。
	if (before !== undefined && before !== status.value?.countedAt) void load(true);
	if (running.value) timer = window.setTimeout(() => { void loadStatus(); }, pollInterval);
}

async function recount(): Promise<void> {
	starting.value = true;
	if (timer != null) window.clearTimeout(timer);
	try {
		await adminApi('count');
		await loadStatus();
	} catch {
		void alert({ type: 'error', text: '集計を始められませんでした' });
	} finally {
		starting.value = false;
	}
}

onUnmounted(() => {
	closed = true;
	if (timer != null) window.clearTimeout(timer);
});

// --- ランキング ---

const rows = ref<Author[] | null>(null);
const rowsError = ref<string | null>(null);
const more = ref(false);
const loading = ref(false);
const users = shallowRef<ReadonlyMap<string, PluginUser>>(new Map());
// 読み直したら、読み込み中の古い結果を捨てる。
let generation = 0;
let offset = 0;

async function load(reset: boolean): Promise<void> {
	if (loading.value && !reset) return;
	const mine = reset ? ++generation : generation;
	loading.value = true;
	rowsError.value = null;
	try {
		const got = await adminApi<{ authors: Author[] }>('ranking', { offset: reset ? 0 : offset });
		if (mine !== generation) return;
		offset = (reset ? 0 : offset) + got.authors.length;
		const kept = reset ? [] : rows.value ?? [];
		const seen = new Set(kept.map(r => r.userId));
		// 集計の途中で順位が動くと、次のページに同じ人が出ることがある。
		rows.value = [...kept, ...got.authors.filter(a => !seen.has(a.userId))];
		more.value = got.authors.length === PAGE_SIZE;
		void loadUsers(got.authors.map(a => a.userId));
	} catch {
		if (mine !== generation) return;
		rows.value ??= [];
		rowsError.value = '読み込めませんでした';
	} finally {
		if (mine === generation) loading.value = false;
	}
}

// アイコンと名前。読めない利用者 (凍結中など) は @ユーザー名@サーバー だけを出す。
async function loadUsers(ids: string[]): Promise<void> {
	if (ids.length === 0) return;
	const got = await getUsers(ids).catch(() => []);
	users.value = new Map([...users.value, ...got.map(u => [u.id, u] as const)]);
}

void loadStatus();
void load(true);
</script>

<style lang="scss" module>
.status {
	padding: 16px;
}

.muted {
	color: var(--MI_THEME-fgTransparentWeak);
	font-size: 0.9em;
}

.err {
	color: var(--MI_THEME-error);
	font-size: 0.9em;
	overflow-wrap: anywhere;
}

.head {
	display: flex;
	align-items: center;
	justify-content: space-between;
	gap: 12px;
}

.list {
	margin: 0;
	padding: 0;
	list-style: none;

	> li + li {
		border-top: solid 1px var(--MI_THEME-divider);
	}
}

.row {
	display: flex;
	align-items: center;
	gap: 12px;
	padding: 10px 16px;
}

.rank {
	min-width: 2.5em;
	text-align: right;
	font-variant-numeric: tabular-nums;
}

.avatar {
	flex-shrink: 0;
	width: 36px;
	height: 36px;
}

.name {
	display: flex;
	flex: 1;
	flex-direction: column;
	min-width: 0;
	overflow-wrap: anywhere;
}

.more {
	margin: 0 auto;
}
</style>
