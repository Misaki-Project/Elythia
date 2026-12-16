<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<template>
<div class="_spacer" style="--MI_SPACER-w: 760px;">
	<div class="_gaps" data-testid="x-admin-pending">
		<div :class="$style.controls">
			<MkSelect v-model="sort" :items="sortItems" :class="$style.select" data-testid="x-admin-pending-sort">
				<template #label>並べ替え</template>
			</MkSelect>
			<MkSelect :key="sort" v-model="order" :items="orderItems" :class="$style.select" data-testid="x-admin-pending-order">
				<template #label>順番</template>
			</MkSelect>
		</div>
		<div v-if="total != null" :class="$style.muted">{{ total }} 件</div>

		<MkLoading v-if="accounts == null"/>
		<div v-else-if="accounts.length === 0 && error == null" :class="$style.muted">承認待ちのアカウントはありません。</div>
		<ul v-if="accounts != null && accounts.length > 0" :class="['_panel', $style.list]">
			<li v-for="a in accounts" :key="a.xUserId" :class="$style.row" data-testid="x-admin-pending-row">
				<div :class="$style.main">
					<div :class="$style.who">
						<a :href="`https://x.com/${a.handle}`" target="_blank" rel="noopener noreferrer">@{{ a.handle }}</a>
						<span v-if="a.displayName" :class="$style.muted">{{ a.displayName }}</span>
					</div>
					<div :class="$style.facts">
						<MkA :to="adminAccountPath(a.xUserId)">購読希望 {{ a.subscribers }} 人</MkA>
						<span>申請: <MkTime :time="a.createdAt"/></span>
					</div>
				</div>
				<button class="_button" :class="$style.approve" :disabled="busy.has(a.xUserId)" @click="review(a, true)">承認</button>
				<button class="_button" :class="$style.reject" :disabled="busy.has(a.xUserId)" @click="review(a, false)">却下</button>
			</li>
		</ul>
		<div v-if="error" :class="$style.err">{{ error }}</div>
		<MkButton v-if="more" v-appear="prefs.infiniteScroll.value ? loadMore : null" :class="$style.more" :disabled="loading" @click="loadMore">もっと見る</MkButton>
	</div>
</div>
</template>

<script lang="ts" setup>
import { computed, ref, watch } from 'vue';
import { api } from './api.js';
import { adminAccountPath } from './moderation.js';
import { MkA, MkButton, MkLoading, MkSelect, MkTime, timelinePreferences, toast } from '@/plugin-api.js';

type Sort = 'requested' | 'subscribers' | 'handle';
type Account = {
	xUserId: string;
	handle: string;
	displayName?: string;
	subscribers: number;
	createdAt: string;
};

const pageSize = 20;

const sortItems: { label: string; value: Sort }[] = [
	{ label: '申請した日時', value: 'requested' },
	{ label: '購読希望の人数', value: 'subscribers' },
	{ label: 'ハンドル名', value: 'handle' },
];
// 順番の呼び方は、並べ替えの項目に合わせる。
const orderLabels: Record<Sort, [asc: string, desc: string]> = {
	requested: ['古い順', '新しい順'],
	subscribers: ['少ない順', '多い順'],
	handle: ['A→Z', 'Z→A'],
};

const prefs = timelinePreferences();
// 既定は申請の古い順 (待たせている順に審査する)。
const sort = ref<Sort>('requested');
const order = ref<'asc' | 'desc'>('asc');
const orderItems = computed<{ label: string; value: 'asc' | 'desc' }[]>(() => [
	{ label: orderLabels[sort.value][0], value: 'asc' },
	{ label: orderLabels[sort.value][1], value: 'desc' },
]);
const accounts = ref<Account[] | null>(null);
const total = ref<number | null>(null);
const more = ref(false);
const loading = ref(false);
const error = ref<string | null>(null);
const busy = ref(new Set<string>());
// 並べ替えを変えたら、読み込み中の古い順番の結果を捨てる。
let generation = 0;

async function load(reset: boolean): Promise<void> {
	if (loading.value && !reset) return;
	const mine = reset ? ++generation : generation;
	loading.value = true;
	error.value = null;
	if (reset) {
		accounts.value = null;
		more.value = false;
	}
	try {
		const offset = reset ? 0 : accounts.value?.length ?? 0;
		const got = await api<{ accounts: Account[]; total: number }>('admin/accounts/pending', { sort: sort.value, desc: order.value === 'desc', offset, limit: pageSize });
		if (mine !== generation) return;
		const seen = new Set((reset ? [] : accounts.value ?? []).map(a => a.xUserId));
		accounts.value = [...(reset ? [] : accounts.value ?? []), ...got.accounts.filter(a => !seen.has(a.xUserId))];
		total.value = got.total;
		more.value = got.accounts.length === pageSize && offset + got.accounts.length < got.total;
	} catch {
		if (mine !== generation) return;
		accounts.value ??= [];
		error.value = '読み込めませんでした';
	} finally {
		if (mine === generation) loading.value = false;
	}
}

function loadMore(): void {
	void load(false);
}

// 審査した行は、読み直さずに一覧から外す (スクロールの位置を保つ)。
async function review(a: Account, approve: boolean): Promise<void> {
	busy.value = new Set(busy.value).add(a.xUserId);
	try {
		await api('admin/review', { xUserId: a.xUserId, approve });
		accounts.value = accounts.value?.filter(x => x.xUserId !== a.xUserId) ?? null;
		if (total.value != null) total.value--;
		void toast(approve ? `@${a.handle} を承認しました` : `@${a.handle} を却下しました`);
	} catch {
		void toast(`@${a.handle} を審査できませんでした`);
	} finally {
		const next = new Set(busy.value);
		next.delete(a.xUserId);
		busy.value = next;
	}
}

watch([sort, order], () => { void load(true); }, { immediate: true });
</script>

<style lang="scss" module>
.controls {
	display: grid;
	grid-template-columns: 1fr 1fr;
	gap: 12px;
}

.select {
	min-width: 0;
}

.list {
	list-style: none;
	margin: 0;
	padding: 0;
}

.row {
	display: flex;
	align-items: center;
	gap: 8px;
	padding: 10px 14px;

	& + & {
		border-top: solid 0.5px var(--MI_THEME-divider);
	}
}

.main {
	flex: 1;
	min-width: 0;
	display: flex;
	flex-direction: column;
	gap: 4px;
}

.who {
	display: flex;
	gap: 8px;
	align-items: baseline;
	flex-wrap: wrap;

	a {
		color: var(--MI_THEME-link);
	}
}

.facts {
	display: flex;
	gap: 4px 12px;
	flex-wrap: wrap;
	font-size: 0.85em;
	opacity: 0.8;

	a {
		color: var(--MI_THEME-link);
	}
}

.approve, .reject {
	padding: 4px 12px;
	border-radius: 999px;
	flex-shrink: 0;
}

.approve {
	background: var(--MI_THEME-accent);
	color: var(--MI_THEME-fgOnAccent);
}

.reject {
	background: var(--MI_THEME-buttonBg);
}

.more {
	margin: 0 auto;
}

.muted {
	opacity: 0.7;
	font-size: 0.9em;
}

.err {
	color: var(--MI_THEME-error);
	font-size: 0.85em;
}
</style>
