<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!--
	ユーザーのXの購読の履歴 (モデレーションの画面から開く)。本体のモデレーションログと同じ形にする:
	日ごとに見出しの入るタイムライン (MkTl) に、操作した人のアイコンと、開くと詳しく出る行 (MkFolder) を並べる。
-->
<template>
<div class="_spacer" style="--MI_SPACER-w: 900px;">
	<div class="_gaps" data-testid="x-admin-user-history-page">
		<div :class="$style.head">
			<MkA :to="`/admin/user/${userId}`">@{{ user?.username ?? userId }}</MkA> のXの購読の履歴
		</div>
		<div :class="$style.links">
			<MkA :to="adminUserSubscriptionsPath(userId)">購読中のアカウントを見る</MkA>
		</div>
		<MkSelect v-model="action" :items="actionItems" data-testid="x-admin-user-history-action">
			<template #label>種類</template>
		</MkSelect>
		<div :class="$style.muted">記録を始める前に解除したものは残っていません。</div>

		<MkLoading v-if="entries == null && error == null"/>
		<div v-else-if="entries != null && entries.length === 0" :class="$style.muted">ありません。</div>
		<MkTl v-else-if="entries != null" :events="timeline" groupBy="d">
			<template #left="{ event }">
				<div>
					<MkAvatar v-if="users.get(event.actor)" :user="users.get(event.actor)!" style="width: 26px; height: 26px;"/>
				</div>
			</template>
			<template #right="{ event }">
				<div style="margin: 4px 0;">
					<MkFolder :key="event.id" data-testid="x-admin-user-subscription-log">
						<template #icon><i :class="actionIcons[event.action]"></i></template>
						<template #label>
							<b :class="$style[actionColors[event.action]]">{{ describeLogEntry(event) }}</b>
							<span>: @{{ event.handle }}</span>
						</template>
						<template #suffix><MkTime :time="event.at"/></template>
						<div class="_gaps_s">
							<div :class="$style.facts">
								<div>{{ event.actor === userId ? '操作した人(本人)' : '操作した人(モデレーター)' }}: <MkA :to="`/admin/user/${event.actor}`" class="_link">@{{ users.get(event.actor)?.username ?? event.actor }}</MkA></div>
								<div>日時: <MkTime :time="event.at" mode="detail"/></div>
							</div>
							<div :class="$style.facts">
								<div>Xのアカウント: <MkA :to="adminAccountPath(event.xUserId)" class="_link">@{{ event.handle }}</MkA></div>
								<div v-if="event.action === 'subscribe' && event.status">購読した時点の状態: {{ statusLabels[event.status] ?? event.status }}</div>
							</div>
						</div>
					</MkFolder>
				</div>
			</template>
		</MkTl>
		<div v-if="error" :class="$style.err">{{ error }}</div>
		<MkButton v-if="more" v-appear="prefs.infiniteScroll.value ? loadMore : null" primary rounded :class="$style.more" :disabled="loading" @click="loadMore">もっと見る</MkButton>
	</div>
</div>
</template>

<script lang="ts" setup>
import { computed, ref, watch } from 'vue';
import { api } from './api.js';
import { adminAccountPath } from './moderation.js';
import { adminUserSubscriptionsPath, describeLogEntry, statusLabels } from './userModeration.js';
import type { SubscriptionLogEntry } from './userModeration.js';
import type { PluginUser } from '@/plugin-api.js';
import { MkA, MkAvatar, MkButton, MkFolder, MkLoading, MkSelect, MkTime, MkTl, getUsers, timelinePreferences } from '@/plugin-api.js';

type Action = SubscriptionLogEntry['action'];

const props = defineProps<{ userId: string }>();

const pageSize = 20;
// 本体のモデレーションログと同じく、足す操作は緑、外す操作は赤、それ以外は色を付けない。
const actionColors: Record<Action, 'logGreen' | 'logRed' | 'logPlain'> = {
	subscribe: 'logGreen',
	approved: 'logGreen',
	unsubscribe: 'logPlain',
	rejected: 'logRed',
	removed: 'logRed',
};
const actionIcons: Record<Action, string> = {
	subscribe: 'ti ti-plus',
	unsubscribe: 'ti ti-minus',
	approved: 'ti ti-check',
	rejected: 'ti ti-x',
	removed: 'ti ti-user-minus',
};
const actionItems: { label: string; value: Action | '' }[] = [
	{ label: 'すべて', value: '' },
	{ label: '購読した', value: 'subscribe' },
	{ label: '購読を解除した', value: 'unsubscribe' },
	{ label: '購読が承認された', value: 'approved' },
	{ label: '購読が却下された', value: 'rejected' },
	{ label: 'モデレーターが購読を外した', value: 'removed' },
];

const prefs = timelinePreferences();
const action = ref<Action | ''>('');
const user = ref<PluginUser | null>(null);
const entries = ref<SubscriptionLogEntry[] | null>(null);
// 本人と、操作したモデレーター。アイコンと名前に使う。
const users = ref(new Map<string, PluginUser>());
const more = ref(false);
const loading = ref(false);
const error = ref<string | null>(null);
// ユーザーや種類を変えたら、読み込み中の古い結果を捨てる。
let generation = 0;

const timeline = computed(() => (entries.value ?? []).map(entry => ({
	id: entry.id,
	timestamp: new Date(entry.at).getTime(),
	data: entry,
})));

async function resolveUsers(ids: string[]): Promise<void> {
	const missing = [...new Set(ids)].filter(id => !users.value.has(id));
	if (missing.length === 0) return;
	const got = await getUsers(missing).catch(() => [] as PluginUser[]);
	const next = new Map(users.value);
	for (const u of got) next.set(u.id, u);
	users.value = next;
	user.value ??= next.get(props.userId) ?? null;
}

async function load(reset: boolean): Promise<void> {
	if (loading.value && !reset) return;
	const mine = reset ? ++generation : generation;
	loading.value = true;
	error.value = null;
	if (reset) {
		entries.value = null;
		more.value = false;
	}
	try {
		const last = reset ? undefined : entries.value?.at(-1)?.id;
		const got = await api<{ entries: SubscriptionLogEntry[] }>('admin/user/subscription-log', {
			userId: props.userId,
			limit: pageSize,
			...(action.value !== '' ? { action: action.value } : {}),
			...(last != null ? { untilId: last } : {}),
		});
		if (mine !== generation) return;
		entries.value = [...(reset ? [] : entries.value ?? []), ...got.entries];
		more.value = got.entries.length === pageSize;
		void resolveUsers(got.entries.map(entry => entry.actor));
	} catch {
		if (mine !== generation) return;
		entries.value ??= [];
		error.value = '読み込めませんでした';
	} finally {
		if (mine === generation) loading.value = false;
	}
}

function loadMore(): void {
	void load(false);
}

watch(() => props.userId, id => {
	user.value = users.value.get(id) ?? null;
	void resolveUsers([id]);
}, { immediate: true });

watch([() => props.userId, action], () => { void load(true); }, { immediate: true });
</script>

<style lang="scss" module>
.head {
	font-weight: bold;

	a {
		color: var(--MI_THEME-link);
	}
}

.links {
	font-size: 0.9em;

	a {
		color: var(--MI_THEME-link);
	}
}

.facts {
	display: flex;
	gap: 4px var(--MI-margin);
	flex-wrap: wrap;

	> div {
		flex: 1;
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

.logGreen {
	color: var(--MI_THEME-success);
}

.logRed {
	color: var(--MI_THEME-error);
}

.logPlain {
	color: inherit;
}
</style>
