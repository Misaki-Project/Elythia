<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<template>
<PageWithHeader>
	<div class="_spacer" style="--MI_SPACER-w: 640px;">
		<div class="_gaps">
			<!-- ほかの画面と同じく、ロールで止められていれば最初からそう伝え、フォームを出さない。 -->
			<section v-if="me != null && !me.policy.subscribe" :class="$style.panel" data-testid="x-subscribe-denied">
				<p :class="$style.hint">あなたのロールでは、Xのアカウントを購読できません。購読中のアカウントは、下からやめられます。</p>
			</section>
			<section v-else :class="$style.panel">
				<form :class="$style.form" @submit.prevent="add()">
					<span :class="$style.at">@</span>
					<input v-model="handle" :class="$style.input" placeholder="Xのユーザー名" maxlength="16" autocomplete="off"/>
					<button class="_button" :class="$style.add" :disabled="busy || handle.trim() === ''" type="submit">購読する</button>
				</form>
				<p :class="$style.hint">
					<template v-if="me?.mode === 'approval'">新しいアカウントは、管理者が承認してから取得が始まります。</template>
					<template v-else>購読するとすぐに取得が始まります。</template>
					購読できるのは {{ me?.maxSubscriptions ?? '-' }} アカウントまでです。
				</p>
				<p v-if="error" :class="$style.error">{{ error }}</p>
			</section>

			<MkLoading v-if="me == null"/>
			<section v-else :class="$style.panel">
				<div v-if="me.subscriptions.length === 0" :class="$style.muted">購読しているアカウントはありません。</div>
				<ul :class="$style.list">
					<li v-for="s in me.subscriptions" :key="s.xUserId" :class="$style.row">
						<!-- アイコンと名前から、x-mirror のプロフィールへ直接飛べる (#96)。 -->
						<MkA :to="profilePath(s.handle)" :class="$style.avatar" :title="`@${s.handle} のプロフィール`">
							<XMedia :path="s.avatarUrl" round>{{ (s.displayName || s.handle).slice(0, 1) }}</XMedia>
						</MkA>
						<div :class="$style.who">
							<MkA :to="profilePath(s.handle)" :class="$style.name" data-testid="x-subscription-profile">{{ s.displayName || s.handle }}</MkA>
							<span :class="[$style.muted, $style.handle]">@{{ s.handle }} <i class="ti ti-brand-x" title="Xのアカウント"></i></span>
							<!-- 購読中でも、直近の巡回が失敗していれば新しいポストは入らない。黙って空のままにしない。 -->
							<span v-if="s.status === 'approved' && s.fetchFailing" :class="$style.failing" data-testid="x-subscription-failing">
								<i class="ti ti-alert-triangle"></i> いまは新しいポストを取得できていません。自動で取り直します。
							</span>
						</div>
						<span :class="[$style.badge, $style[s.status]]">{{ statusLabel[s.status] }}</span>
						<button class="_button" :class="$style.remove" title="購読をやめる" @click="remove(s.xUserId)"><i class="ti ti-x"></i></button>
					</li>
				</ul>
			</section>
		</div>
	</div>
</PageWithHeader>
</template>

<script lang="ts" setup>
import { onMounted, ref } from 'vue';
import XMedia from './XMedia.vue';
import { api, profilePath, XMirrorApiError } from './api.js';
import type { Policy, Subscription } from './api.js';
import { MkA, MkLoading, PageWithHeader, definePage } from '@/plugin-api.js';

type Me = { subscriptions: Subscription[]; maxSubscriptions: number; mode: 'approval' | 'open'; externalFetchEnabled: boolean; policy: Policy };

const statusLabel: Record<Subscription['status'], string> = { pending: '承認待ち', approved: '購読中', rejected: '取得できません' };
const errorLabel: Record<string, string> = {
	SUBSCRIPTION_LIMIT: '購読できる数の上限に達しています。',
	ACCOUNT_LIMIT: 'サーバー全体で購読できるアカウントの上限に達しています。',
	ACCOUNT_REJECTED: 'このアカウントは購読できません。',
	INVALID_REQUEST: 'ユーザー名の形式が正しくありません。',
	ACCOUNT_BLOCKED: 'このアカウントは、モデレーターが取得を止めています。',
	// FxTwitter は実在するアカウントにも一時的に404を返すので、「無い」とは言い切らない (#96)。
	NO_SUCH_ACCOUNT: 'いまはこのアカウントを購読できませんでした。Xが一時的に答えないことがあるので、しばらく経ってから購読し直してください。',
	FETCH_UNAVAILABLE: 'いまはこのアカウントを購読できませんでした。Xが一時的に答えないことがあるので、しばらく経ってから購読し直してください。',
	NOT_ALLOWED_BY_ROLE: 'あなたのロールでは、Xアカウントを購読できません。',
};

const me = ref<Me | null>(null);
const handle = ref('');
const busy = ref(false);
const error = ref<string | null>(null);

async function reload(): Promise<void> {
	me.value = await api<Me>('me');
}

async function add(): Promise<void> {
	busy.value = true;
	error.value = null;
	try {
		await api('subscribe', { handle: handle.value.trim() });
		handle.value = '';
		await reload();
	} catch (err) {
		const code = err instanceof XMirrorApiError ? err.code : '';
		error.value = errorLabel[code] ?? '購読できませんでした。';
	} finally {
		busy.value = false;
	}
}

async function remove(xUserId: string): Promise<void> {
	await api('unsubscribe', { xUserId });
	await reload();
}

onMounted(() => { void reload(); });

definePage(() => ({ title: 'Xの購読', icon: 'ti ti-brand-x' }));
</script>

<style lang="scss" module>
.panel {
	padding: 14px 16px;
	border-radius: var(--MI-radius, 12px);
	background: var(--MI_THEME-panel);
}

.form {
	display: flex;
	align-items: center;
	gap: 8px;
}

.at {
	opacity: 0.6;
}

.input {
	flex: 1;
	min-width: 0;
	padding: 8px 10px;
	border: solid 1px var(--MI_THEME-divider);
	border-radius: 8px;
	background: var(--MI_THEME-bg);
	color: var(--MI_THEME-fg);
	font: inherit;
}

.add {
	padding: 8px 16px;
	border-radius: 999px;
	background: var(--MI_THEME-accent);
	color: var(--MI_THEME-fgOnAccent);

	&:disabled {
		opacity: 0.5;
	}
}

.hint {
	margin: 8px 0 0;
	font-size: 0.85em;
	color: var(--MI_THEME-fgTransparentWeak);
}

.error {
	margin: 6px 0 0;
	font-size: 0.85em;
	color: var(--MI_THEME-error);
}

.list {
	margin: 0;
	padding: 0;
	list-style: none;
}

.row {
	display: flex;
	align-items: center;
	gap: 10px;
	padding: 8px 0;

	& + & {
		border-top: solid 1px var(--MI_THEME-divider);
	}
}

.who {
	flex: 1;
	min-width: 0;
	display: flex;
	flex-direction: column;
	gap: 2px;
}

.avatar {
	display: block;
	flex-shrink: 0;
	align-self: flex-start;
	width: 40px;
	height: 40px;
	overflow: clip;
	border-radius: 50%;
}

.name,
.handle {
	overflow: hidden;
	text-overflow: ellipsis;
	white-space: nowrap;
}

.name {
	font-weight: bold;
	color: inherit;
}

.muted {
	color: var(--MI_THEME-fgTransparentWeak);
	font-size: 0.9em;
}

.failing {
	font-size: 0.85em;
	color: var(--MI_THEME-warn);
}

.badge {
	padding: 2px 10px;
	border-radius: 999px;
	font-size: 0.8em;
}

.approved {
	background: var(--MI_THEME-accentedBg);
	color: var(--MI_THEME-accent);
}

.pending {
	background: var(--MI_THEME-warnBg, rgba(255, 180, 0, 0.15));
	color: var(--MI_THEME-warn);
}

.rejected {
	background: var(--MI_THEME-buttonBg);
	color: var(--MI_THEME-error);
}

.remove {
	padding: 6px;
	border-radius: 6px;
	opacity: 0.6;

	&:hover {
		opacity: 1;
		background: var(--MI_THEME-buttonHoverBg);
	}
}
</style>
