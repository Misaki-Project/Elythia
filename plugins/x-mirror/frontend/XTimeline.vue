<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<template>
<!-- 本体のタイムラインと同じく、設定に従って上から引っ張ると読み直す (#94)。 -->
<component :is="prefs.pullToRefresh.value ? MkPullToRefresh : 'div'" :refresher="() => load(false)" :class="[$style.root, { [$style.inDeck]: inDeck }]">
	<div v-if="!inDeck" :class="$style.bar">
		<!-- アカウントを選んでいるときは、範囲の切り替えの代わりにそのアカウントを出す。 -->
		<div v-if="accountId" :class="$style.scopes">
			<MkA v-if="account" :to="profilePath(account.handle)" :class="[$style.scope, $style.active]">@{{ account.handle }}</MkA>
		</div>
		<div v-else :class="$style.scopes">
			<button class="_button" :class="[$style.scope, { [$style.active]: scope === 'subscribed' }]" @click="scope = 'subscribed'">購読中</button>
			<button class="_button" :class="[$style.scope, { [$style.active]: scope === 'all' }]" @click="scope = 'all'">すべて</button>
		</div>
		<MkA to="/plugin/x-mirror/subscriptions" :class="$style.manage"><i class="ti ti-settings"></i> 購読の管理</MkA>
	</div>
	<MkLoading v-if="posts == null && !denied"/>
	<div v-else-if="denied" :class="$style.empty">あなたのロールでは、Xのタイムラインを使えません。</div>
	<div v-else-if="posts == null || posts.length === 0" :class="$style.empty">
		<template v-if="notSubscribed">
			<p>選んだアカウントを購読していません。カラムの「アカウント」から選び直してください。</p>
			<MkA to="/plugin/x-mirror/subscriptions" :class="$style.link">購読の管理</MkA>
		</template>
		<p v-else-if="accountId">このアカウントのポストはまだありません。</p>
		<template v-else-if="scope === 'subscribed'">
			<p>購読中のアカウントのポストはまだありません。</p>
			<MkA to="/plugin/x-mirror/subscriptions" :class="$style.link">購読するアカウントを追加する</MkA>
		</template>
		<p v-else>表示できるポストがありません。</p>
	</div>
	<div v-else :class="[$style.notes, { _panel: !inDeck }]">
		<XNote v-for="p in posts" :key="p.entryId ?? p.id" :post="p" :class="$style.note"/>
	</div>
	<!-- 本体のタイムラインと同じく、設定に従って下まで来たら続きを自動で読む (#94)。 -->
	<button v-if="more" v-appear="prefs.infiniteScroll.value ? loadOlder : null" class="_button" :class="$style.more" :disabled="loading" @click="loadOlder">
		<div v-if="!loading">もっと見る</div>
		<MkLoading v-else :inline="true"/>
	</button>
</component>
</template>

<script lang="ts" setup>
import { computed, ref, watch } from 'vue';
import XNote from './XNote.vue';
import { api, deniedByRole, profilePath } from './api.js';
import type { XPost } from './api.js';
import { MkA, MkLoading, MkPullToRefresh, timelinePreferences } from '@/plugin-api.js';

const props = defineProps<{ settings: Record<string, string>; inDeck: boolean }>();
// デッキのカラムの見出しを、選んだアカウントに合わせる (本体の plugin-api の PluginTimelineEmits)。
const emit = defineEmits<{ (ev: 'title', title: string | null): void }>();

// アカウントを選んでいれば、そのアカウントのポストとリポストだけを出す。
const accountId = computed(() => props.settings.account || '');
const account = ref<{ xUserId: string; handle: string } | null>(null);
const notSubscribed = ref(false);

const scope = ref(props.settings.scope === 'all' ? 'all' : 'subscribed');
const posts = ref<XPost[] | null>(null);
const more = ref(false);
const loading = ref(false);
const denied = ref(false);
const pageSize = 20;
const prefs = timelinePreferences();

function loadOlder(): void {
	if (loading.value || !more.value) return;
	void load(true);
}

// 読み直し (引っ張る・購読中とすべての切り替え) の途中に届いた古い続きの応答で、
// 新しい一覧を上書きしない。
let generation = 0;

async function load(append: boolean): Promise<void> {
	const mine = append ? generation : ++generation;
	loading.value = true;
	try {
		const current = append ? posts.value ?? [] : [];
		const last = current.at(-1);
		const untilId = last != null ? last.entryId ?? last.id : '';
		const res = await api<{ posts: XPost[]; account?: { xUserId: string; handle: string }; notSubscribed?: boolean }>('timeline', {
			scope: scope.value,
			reposts: props.settings.reposts === 'hide' ? 'hide' : 'show',
			replies: props.settings.replies === 'hide' ? 'hide' : 'show',
			...(accountId.value !== '' ? { xUserId: accountId.value } : {}),
			untilId,
			limit: pageSize,
		});
		if (mine !== generation) return;
		if (accountId.value !== '') {
			account.value = res.account ?? null;
			notSubscribed.value = res.notSubscribed === true;
			// ハンドルが変わっても、IDで選んでいるので見出しは今のハンドルになる。
			emit('title', res.account != null ? `X: @${res.account.handle}` : null);
		}
		posts.value = [...current, ...res.posts];
		more.value = res.posts.length === pageSize;
	} catch (err) {
		if (mine !== generation) return;
		denied.value = deniedByRole(err);
		if (!denied.value) console.error('[x-mirror] failed to load the timeline', err);
		posts.value ??= [];
	} finally {
		if (mine === generation) loading.value = false;
	}
}

// 購読中とすべてを切り替えたときだけ一覧を消す。引っ張って読み直すときは、読めるまで
// 今の一覧を残す (読めなければそのまま)。
watch(scope, () => {
	posts.value = null;
	void load(false);
}, { immediate: true });

function reloadTimeline(): Promise<void> {
	return load(false);
}

defineExpose({ reloadTimeline });
</script>

<style lang="scss" module>
.root {
	container-type: inline-size;
}

.bar {
	display: flex;
	align-items: center;
	justify-content: space-between;
	margin-bottom: var(--MI-margin, 16px);
	font-size: 0.9em;
}

.scopes {
	display: flex;
	gap: 4px;
	padding: 4px;
	border-radius: 999px;
	background: var(--MI_THEME-panel);
}

.scope {
	padding: 4px 14px;
	border-radius: 999px;
	opacity: 0.7;
}

.active {
	background: var(--MI_THEME-accentedBg);
	color: var(--MI_THEME-accent);
	opacity: 1;
}

.manage {
	color: var(--MI_THEME-link);
}

.notes {
	overflow: clip;
}

.note:not(:last-child) {
	border-bottom: solid 0.5px var(--MI_THEME-divider);
}

.inDeck .notes {
	background: var(--MI_THEME-panel);
}

.empty {
	padding: 32px 16px;
	text-align: center;
	color: var(--MI_THEME-fgTransparentWeak);

	p {
		margin: 0 0 8px;
	}
}

.link {
	color: var(--MI_THEME-link);
}

.more {
	display: block;
	width: 100%;
	margin-top: var(--MI-margin, 16px);
	padding: 12px;
	border-radius: var(--MI-radius, 12px);
	background: var(--MI_THEME-panel);
}

.inDeck .more {
	margin-top: 0;
	border-radius: 0;
}
</style>
