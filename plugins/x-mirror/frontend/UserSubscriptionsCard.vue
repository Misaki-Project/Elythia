<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!--
	モデレーションの画面 (コントロールパネル > ユーザー > 概要) の admin:user の欄。
	そのユーザーが購読中のXアカウントと、購読の履歴を出す。リモートのユーザーは
	購読できないので出さない。
-->
<template>
<MkFolder v-if="userId != null" :defaultOpen="true" data-testid="x-admin-user-subscriptions">
	<template #icon><i class="ti ti-brand-x"></i></template>
	<template #label>Xの購読</template>
	<template v-if="subscriptions != null" #suffix>{{ subscriptions.length }}</template>
	<div class="_gaps_m">
		<div class="_gaps_s">
			<div :class="$style.heading">購読中のアカウント</div>
			<MkLoading v-if="subscriptions == null && loadError == null"/>
			<div v-else-if="subscriptions != null && subscriptions.length === 0" :class="$style.muted">購読していません。</div>
			<ul v-else-if="subscriptions != null" :class="$style.list">
				<li v-for="s in subscriptions" :key="s.xUserId" :class="$style.row" data-testid="x-admin-user-subscription">
					<div :class="$style.who">
						<MkA :to="adminAccountPath(s.xUserId)">@{{ s.handle }}</MkA>
						<span v-if="s.displayName" :class="$style.muted">{{ s.displayName }}</span>
						<span :class="s.status === 'approved' ? $style.muted : $style.warn">{{ statusLabels[s.status] ?? s.status }}</span>
						<span v-if="s.blocked" :class="$style.err">取得を止めています</span>
						<span v-if="s.lastError" :class="$style.err">{{ s.lastError }}</span>
						<span v-if="s.gapDetectedAt" :class="$style.warn">取りこぼしあり</span>
					</div>
					<div :class="$style.facts">
						<span>購読: <MkTime :time="s.subscribedAt"/></span>
						<span>最後の取得: <MkTime v-if="s.lastPolledAt" :time="s.lastPolledAt"/><template v-else>未取得</template></span>
					</div>
				</li>
			</ul>
		</div>

		<div class="_gaps_s">
			<div :class="$style.heading">購読の履歴</div>
			<div :class="$style.muted">記録を始める前に解除したものは残っていません。</div>
			<MkLoading v-if="entries == null && loadError == null"/>
			<div v-else-if="entries != null && entries.length === 0" :class="$style.muted">ありません。</div>
			<ul v-else-if="entries != null" :class="$style.list">
				<li v-for="entry in entries" :key="entry.id" :class="$style.row" data-testid="x-admin-user-subscription-log">
					<div :class="$style.who">
						<MkTime :time="entry.at" mode="detail"/>
						<MkA :to="adminAccountPath(entry.xUserId)">@{{ entry.handle }}</MkA>
						<span>{{ describe(entry) }}</span>
					</div>
					<div v-if="entry.actor !== userId && actors.get(entry.actor)" :class="$style.facts">
						操作した人: <MkA :to="`/admin/user/${entry.actor}`">@{{ actors.get(entry.actor)?.username }}</MkA>
					</div>
				</li>
			</ul>
			<MkButton v-if="more" :class="$style.more" :disabled="loading" @click="loadLog(false)">もっと見る</MkButton>
		</div>
		<div v-if="loadError" :class="$style.err">{{ loadError }}</div>
	</div>
</MkFolder>
</template>

<script lang="ts" setup>
import { computed, ref, watch } from 'vue';
import { api } from './api.js';
import { adminAccountPath } from './moderation.js';
import type { PluginUser, SlotContext } from '@/plugin-api.js';
import { MkA, MkButton, MkFolder, MkLoading, MkTime, getUsers } from '@/plugin-api.js';

type Subscription = {
	xUserId: string;
	handle: string;
	displayName?: string;
	status: string;
	subscribedAt: string;
	lastPolledAt?: string;
	lastError?: string;
	gapDetectedAt?: string;
	blocked?: boolean;
};
type Entry = {
	id: string;
	xUserId: string;
	handle: string;
	action: 'subscribe' | 'unsubscribe' | 'approved' | 'rejected' | 'removed';
	status?: string;
	actor: string;
	at: string;
};

const props = defineProps<{ ctx: SlotContext }>();

const pageSize = 20;
const statusLabels: Record<string, string> = { approved: '承認済み', pending: '承認待ち', rejected: '却下' };

// リモートのユーザーは x-mirror を使えない。
const userId = computed(() => props.ctx.user != null && props.ctx.user.host == null ? props.ctx.user.id : null);
const subscriptions = ref<Subscription[] | null>(null);
const entries = ref<Entry[] | null>(null);
const actors = ref(new Map<string, PluginUser>());
const more = ref(false);
const loading = ref(false);
const loadError = ref<string | null>(null);

function describe(entry: Entry): string {
	switch (entry.action) {
		case 'subscribe': return entry.status === 'pending' ? '購読した(承認待ち)' : '購読した';
		case 'unsubscribe': return '購読を解除した';
		case 'approved': return '購読が承認された';
		case 'rejected': return '購読が却下された';
		case 'removed': return 'モデレーターが購読を外した';
	}
	return entry.action;
}

// 本人以外 (モデレーター) の操作は、誰が行ったかを出す。
async function resolveActors(list: Entry[]): Promise<void> {
	const ids = [...new Set(list.map(item => item.actor).filter(id => id !== userId.value && !actors.value.has(id)))];
	if (ids.length === 0) return;
	const users = await getUsers(ids).catch(() => [] as PluginUser[]);
	const next = new Map(actors.value);
	for (const u of users) next.set(u.id, u);
	actors.value = next;
}

async function loadLog(reset: boolean): Promise<void> {
	const id = userId.value;
	// 別のユーザーへ移ったとき (reset) は、前のユーザーの読み込みを待たない。
	if (id == null || (loading.value && !reset)) return;
	loading.value = true;
	try {
		const last = reset ? undefined : entries.value?.at(-1)?.id;
		const got = await api<{ entries: Entry[] }>('admin/user/subscription-log', { userId: id, limit: pageSize, ...(last != null ? { untilId: last } : {}) });
		if (id !== userId.value) return;
		entries.value = [...(reset ? [] : entries.value ?? []), ...got.entries];
		more.value = got.entries.length === pageSize;
		void resolveActors(got.entries);
	} catch {
		loadError.value = '読み込めませんでした';
	} finally {
		loading.value = false;
	}
}

watch(userId, async id => {
	subscriptions.value = null;
	entries.value = null;
	loadError.value = null;
	if (id == null) return;
	try {
		const got = await api<{ subscriptions: Subscription[] }>('admin/user/subscriptions', { userId: id });
		if (id === userId.value) subscriptions.value = got.subscriptions;
	} catch {
		loadError.value = '読み込めませんでした';
	}
	await loadLog(true);
}, { immediate: true });
</script>

<style lang="scss" module>
.heading {
	font-weight: bold;
	font-size: 0.9em;
}

.list {
	list-style: none;
	margin: 0;
	padding: 0;
}

.row {
	display: flex;
	flex-direction: column;
	gap: 2px;
	padding: 6px 0;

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

	a {
		color: var(--MI_THEME-link);
	}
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
