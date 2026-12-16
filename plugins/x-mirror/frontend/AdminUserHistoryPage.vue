<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!-- ユーザーのXの購読の履歴 (モデレーションの画面から開く)。新しい順で、スクロールで続きを読む。 -->
<template>
<div class="_spacer" style="--MI_SPACER-w: 760px;">
	<div class="_gaps" data-testid="x-admin-user-history-page">
		<div :class="$style.head">
			<MkA :to="`/admin/user/${userId}`">@{{ user?.username ?? userId }}</MkA> のXの購読の履歴
		</div>
		<MkA :to="adminUserSubscriptionsPath(userId)" :class="$style.small">購読中のアカウントを見る</MkA>
		<div :class="$style.muted">記録を始める前に解除したものは残っていません。</div>

		<MkLoading v-if="entries == null && error == null"/>
		<div v-else-if="entries != null && entries.length === 0" :class="$style.muted">ありません。</div>
		<ul v-else-if="entries != null" :class="['_panel', $style.list]">
			<li v-for="entry in entries" :key="entry.id" :class="$style.row" data-testid="x-admin-user-subscription-log">
				<div :class="$style.who">
					<MkTime :time="entry.at" mode="detail"/>
					<MkA :to="adminAccountPath(entry.xUserId)">@{{ entry.handle }}</MkA>
					<span>{{ describeLogEntry(entry) }}</span>
				</div>
				<div v-if="entry.actor !== userId && actors.get(entry.actor)" :class="$style.facts">
					操作した人: <MkA :to="`/admin/user/${entry.actor}`">@{{ actors.get(entry.actor)?.username }}</MkA>
				</div>
			</li>
		</ul>
		<div v-if="error" :class="$style.err">{{ error }}</div>
		<MkButton v-if="more" v-appear="prefs.infiniteScroll.value ? loadMore : null" :class="$style.more" :disabled="loading" @click="loadMore">もっと見る</MkButton>
	</div>
</div>
</template>

<script lang="ts" setup>
import { ref, watch } from 'vue';
import { api } from './api.js';
import { adminAccountPath } from './moderation.js';
import { adminUserSubscriptionsPath, describeLogEntry } from './userModeration.js';
import type { SubscriptionLogEntry } from './userModeration.js';
import type { PluginUser } from '@/plugin-api.js';
import { MkA, MkButton, MkLoading, MkTime, getUsers, timelinePreferences } from '@/plugin-api.js';

const props = defineProps<{ userId: string }>();

const pageSize = 20;
const prefs = timelinePreferences();
const user = ref<PluginUser | null>(null);
const entries = ref<SubscriptionLogEntry[] | null>(null);
const actors = ref(new Map<string, PluginUser>());
const more = ref(false);
const loading = ref(false);
const error = ref<string | null>(null);

// 本人以外 (モデレーター) の操作は、誰が行ったかを出す。
async function resolveActors(list: SubscriptionLogEntry[]): Promise<void> {
	const ids = [...new Set(list.map(item => item.actor).filter(id => id !== props.userId && !actors.value.has(id)))];
	if (ids.length === 0) return;
	const users = await getUsers(ids).catch(() => [] as PluginUser[]);
	const next = new Map(actors.value);
	for (const u of users) next.set(u.id, u);
	actors.value = next;
}

async function load(reset: boolean): Promise<void> {
	const id = props.userId;
	// 別のユーザーへ移ったとき (reset) は、前のユーザーの読み込みを待たない。
	if (loading.value && !reset) return;
	loading.value = true;
	try {
		const last = reset ? undefined : entries.value?.at(-1)?.id;
		const got = await api<{ entries: SubscriptionLogEntry[] }>('admin/user/subscription-log', { userId: id, limit: pageSize, ...(last != null ? { untilId: last } : {}) });
		if (id !== props.userId) return;
		entries.value = [...(reset ? [] : entries.value ?? []), ...got.entries];
		more.value = got.entries.length === pageSize;
		void resolveActors(got.entries);
	} catch {
		if (id === props.userId) error.value = '読み込めませんでした';
	} finally {
		loading.value = false;
	}
}

function loadMore(): void {
	void load(false);
}

watch(() => props.userId, id => {
	user.value = null;
	entries.value = null;
	error.value = null;
	more.value = false;
	void getUsers([id]).then(users => { if (id === props.userId) user.value = users[0] ?? null; }).catch(() => {});
	void load(true);
}, { immediate: true });
</script>

<style lang="scss" module>
.head {
	font-weight: bold;

	a {
		color: var(--MI_THEME-link);
	}
}

.small {
	font-size: 0.9em;
	color: var(--MI_THEME-link);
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
</style>
