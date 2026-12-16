<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!--
	モデレーションの画面 (コントロールパネル > ユーザー > 概要) の admin:user の欄。
	購読中のアカウントと購読の履歴は件数が多くなるので、ここには件数と、それぞれの
	ページへのリンクだけを出す。リモートのユーザーは購読できないので出さない。
-->
<template>
<div v-if="userId != null" class="_gaps_s" data-testid="x-admin-user-subscriptions">
	<MkA :to="adminUserSubscriptionsPath(userId)" class="_panel" :class="$style.link" data-testid="x-admin-user-subscriptions-link">
		<i class="ti ti-brand-x"></i>
		<span :class="$style.label">Xの購読中のアカウント</span>
		<span :class="$style.muted">{{ count ?? '' }}</span>
		<i class="ti ti-chevron-right"></i>
	</MkA>
	<MkA :to="adminUserHistoryPath(userId)" class="_panel" :class="$style.link" data-testid="x-admin-user-history-link">
		<i class="ti ti-history"></i>
		<span :class="$style.label">Xの購読の履歴</span>
		<i class="ti ti-chevron-right"></i>
	</MkA>
</div>
</template>

<script lang="ts" setup>
import { computed, ref, watch } from 'vue';
import { api } from './api.js';
import { adminUserHistoryPath, adminUserSubscriptionsPath } from './userModeration.js';
import type { UserSubscription } from './userModeration.js';
import type { SlotContext } from '@/plugin-api.js';
import { MkA } from '@/plugin-api.js';

const props = defineProps<{ ctx: SlotContext }>();

// リモートのユーザーは x-mirror を使えない。
const userId = computed(() => props.ctx.user != null && props.ctx.user.host == null ? props.ctx.user.id : null);
const count = ref<number | null>(null);

watch(userId, async id => {
	count.value = null;
	if (id == null) return;
	const got = await api<{ subscriptions: UserSubscription[] }>('admin/user/subscriptions', { userId: id }).catch(() => null);
	if (got != null && id === userId.value) count.value = got.subscriptions.length;
}, { immediate: true });
</script>

<style lang="scss" module>
.link {
	display: flex;
	align-items: center;
	gap: 10px;
	padding: 12px 16px;
}

.label {
	flex: 1;
}

.muted {
	opacity: 0.7;
	font-size: 0.9em;
}
</style>
