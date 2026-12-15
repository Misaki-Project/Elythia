<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<template>
<div class="_spacer" style="--MI_SPACER-w: 760px;">
	<div class="_gaps" data-testid="x-admin-accounts">
		<div :class="$style.controls">
			<MkSelect v-model="sort" :items="sortItems" :class="$style.select" data-testid="x-admin-accounts-sort">
				<template #label>並べ替え</template>
			</MkSelect>
			<MkSelect :key="sort" v-model="order" :items="orderItems" :class="$style.select" data-testid="x-admin-accounts-order">
				<template #label>順番</template>
			</MkSelect>
		</div>
		<div v-if="total != null" :class="$style.muted">{{ total }} 件</div>

		<MkLoading v-if="accounts == null"/>
		<div v-else-if="accounts.length === 0 && error == null" :class="$style.muted">購読中のアカウントはありません。</div>
		<!-- 行を開くと、そのアカウントの購読者とモデレーションの画面へ移る。 -->
		<ul v-if="accounts != null && accounts.length > 0" :class="['_panel', $style.list]">
			<li v-for="a in accounts" :key="a.xUserId" :class="$style.row" data-testid="x-admin-approved">
				<div :class="$style.who">
					<MkA :to="adminAccountPath(a.xUserId)">@{{ a.handle }}</MkA>
					<span v-if="a.displayName" :class="$style.muted">{{ a.displayName }}</span>
					<span v-if="a.lastError" :class="$style.err">{{ a.lastError }}</span>
					<span v-if="a.gapDetectedAt" :class="$style.warn">取りこぼしあり</span>
				</div>
				<div :class="$style.facts">
					<span>購読者 {{ a.subscribers }} 人</span>
					<span>ポスト {{ a.posts ?? 0 }} 件</span>
					<span>最新のポスト: <MkTime v-if="a.latestPostAt" :time="a.latestPostAt"/><template v-else>なし</template></span>
					<span>最後の取得: <MkTime v-if="a.lastPolledAt" :time="a.lastPolledAt"/><template v-else>未取得</template></span>
					<span v-if="a.reviewedAt">承認: <MkTime :time="a.reviewedAt"/></span>
				</div>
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
import { MkA, MkButton, MkLoading, MkSelect, MkTime, timelinePreferences } from '@/plugin-api.js';

type Sort = 'subscribers' | 'lastPolled' | 'error' | 'handle' | 'reviewed' | 'posts' | 'latestPost';
type Account = {
	xUserId: string;
	handle: string;
	displayName?: string;
	subscribers: number;
	posts?: number;
	latestPostAt?: string;
	lastPolledAt?: string;
	reviewedAt?: string;
	lastError?: string;
	gapDetectedAt?: string;
};

const pageSize = 20;

const sortItems: { label: string; value: Sort }[] = [
	{ label: '承認した日時', value: 'reviewed' },
	{ label: '購読者数', value: 'subscribers' },
	{ label: '最後に取得した日時', value: 'lastPolled' },
	{ label: 'エラー(エラーと取りこぼしのあるもの)', value: 'error' },
	{ label: 'ハンドル名', value: 'handle' },
	{ label: '保持しているポストの数', value: 'posts' },
	{ label: '最新のポストの日時', value: 'latestPost' },
];
// 順番の呼び方は、並べ替えの項目に合わせる。
const orderLabels: Record<Sort, [desc: string, asc: string]> = {
	reviewed: ['新しい順', '古い順'],
	subscribers: ['多い順', '少ない順'],
	lastPolled: ['新しい順', '古い順(未取得が先)'],
	error: ['エラーを先に', 'エラーを後に'],
	handle: ['Z→A', 'A→Z'],
	posts: ['多い順', '少ない順'],
	latestPost: ['新しい順', '古い順(ポスト無しが先)'],
};

const prefs = timelinePreferences();
const sort = ref<Sort>('reviewed');
const order = ref<'desc' | 'asc'>('desc');
const orderItems = computed<{ label: string; value: 'desc' | 'asc' }[]>(() => [
	{ label: orderLabels[sort.value][0], value: 'desc' },
	{ label: orderLabels[sort.value][1], value: 'asc' },
]);
const accounts = ref<Account[] | null>(null);
const total = ref<number | null>(null);
const more = ref(false);
const loading = ref(false);
const error = ref<string | null>(null);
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
		const got = await api<{ accounts: Account[]; total: number }>('admin/accounts/approved', { sort: sort.value, desc: order.value === 'desc', offset, limit: pageSize });
		if (mine !== generation) return;
		// 読んでいる間に増減していても、同じアカウントを2回出さない。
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
	flex-direction: column;
	gap: 4px;
	padding: 10px 14px;

	& + & {
		border-top: solid 0.5px var(--MI_THEME-divider);
	}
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

.warn {
	color: var(--MI_THEME-warn);
	font-size: 0.85em;
}
</style>
