<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!-- ユーザーが購読中のXアカウント (モデレーションの画面から開く)。 -->
<template>
<div class="_spacer" style="--MI_SPACER-w: 760px;">
	<div class="_gaps" data-testid="x-admin-user-subscriptions-page">
		<div :class="$style.head">
			<MkA :to="`/admin/user/${userId}`">@{{ user?.username ?? userId }}</MkA> が購読中のXアカウント
			<span v-if="subscriptions != null" :class="$style.muted">{{ subscriptions.length }} 件</span>
		</div>
		<MkA :to="adminUserHistoryPath(userId)" :class="$style.small">購読の履歴を見る</MkA>

		<MkLoading v-if="subscriptions == null && error == null"/>
		<div v-else-if="subscriptions != null && subscriptions.length === 0" :class="$style.muted">購読していません。</div>
		<ul v-else-if="subscriptions != null" :class="['_panel', $style.list]">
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
		<div v-if="error" :class="$style.err">{{ error }}</div>
	</div>
</div>
</template>

<script lang="ts" setup>
import { ref, watch } from 'vue';
import { api } from './api.js';
import { adminAccountPath } from './moderation.js';
import { adminUserHistoryPath, statusLabels } from './userModeration.js';
import type { UserSubscription } from './userModeration.js';
import type { PluginUser } from '@/plugin-api.js';
import { MkA, MkLoading, MkTime, getUsers } from '@/plugin-api.js';

const props = defineProps<{ userId: string }>();

const user = ref<PluginUser | null>(null);
const subscriptions = ref<UserSubscription[] | null>(null);
const error = ref<string | null>(null);

watch(() => props.userId, async id => {
	user.value = null;
	subscriptions.value = null;
	error.value = null;
	void getUsers([id]).then(users => { if (id === props.userId) user.value = users[0] ?? null; }).catch(() => {});
	try {
		const got = await api<{ subscriptions: UserSubscription[] }>('admin/user/subscriptions', { userId: id });
		if (id === props.userId) subscriptions.value = got.subscriptions;
	} catch {
		if (id === props.userId) error.value = '読み込めませんでした';
	}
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

.muted {
	opacity: 0.7;
	font-size: 0.9em;
	font-weight: normal;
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
