<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<template>
<div class="_spacer" style="--MI_SPACER-w: 760px;">
	<MkLoading v-if="data == null && error == null"/>
	<div v-else-if="error" :class="$style.muted">{{ error }}</div>
	<div v-else-if="data" class="_gaps" data-testid="x-admin-account">
		<div class="_panel" :class="$style.head">
			<div :class="$style.avatar">
				<XMedia :path="data.profile?.avatarUrl" round>{{ (data.profile?.name ?? data.handle).slice(0, 1) }}</XMedia>
			</div>
			<div :class="$style.names">
				<b>{{ data.profile?.name ?? data.account?.displayName ?? data.handle }}</b>
				<MkA v-if="data.handle" :to="profilePath(data.handle)" :class="$style.link">@{{ data.handle }} <i class="ti ti-brand-x"></i></MkA>
				<span :class="$style.muted">ID: {{ data.xUserId }}</span>
			</div>
		</div>

		<MkFolder :defaultOpen="true">
			<template #label>購読の状態</template>
			<div class="_gaps_s">
				<template v-if="data.account">
					<div>状態: <b>{{ statusLabel }}</b></div>
					<div v-if="requester" :class="$style.user">
						最初に購読した人:
						<MkAvatar :user="requester" :class="$style.userAvatar" link preview/>
						<MkUserName :user="requester" :nowrap="true"/>
					</div>
					<div>購読が始まった日時: <MkTime :time="data.account.createdAt" mode="detail"/></div>
					<div v-if="data.account.reviewedAt">
						{{ data.account.status === 'rejected' ? '却下' : '承認' }}した日時: <MkTime :time="data.account.reviewedAt" mode="detail"/><template v-if="data.account.reviewedBy === 'auto'">(誰でも追加できる設定で自動)</template>
					</div>
					<div v-if="data.account.status === 'pending'" :class="$style.buttons">
						<MkButton primary :disabled="busy" @click="review(true)">承認する</MkButton>
						<MkButton :disabled="busy" @click="review(false)">却下する</MkButton>
					</div>
				</template>
				<div v-else :class="$style.muted">このアカウントは誰も購読していません(引用や返信、プロフィールを開いたときにだけ取り込まれています)。</div>
			</div>
		</MkFolder>

		<MkFolder v-if="data.account" :defaultOpen="true" data-testid="x-admin-all-timeline">
			<template #label>「すべて」のタイムライン</template>
			<div class="_gaps_s">
				<MkSelect :modelValue="data.account.allTimeline" :items="allTimelineItems" :disabled="busy" @update:modelValue="v => changeAllTimeline(v)">
					<template #label>このアカウントのポストとリポスト</template>
				</MkSelect>
				<div :class="$style.muted">
					今のバッジは「{{ badgeLabel }}」で、既定では{{ data.badgeInAllTimeline ? '出します' : '出しません' }}。「購読中」のタイムラインとプロフィールは変わりません。
				</div>
			</div>
		</MkFolder>

		<MkFolder :defaultOpen="true">
			<template #label>取得の状態</template>
			<div class="_gaps_s">
				<template v-if="data.account">
					<div>最後に取得した日時: <MkTime v-if="data.account.lastPolledAt" :time="data.account.lastPolledAt" mode="detail"/><template v-else>未取得</template></div>
					<div v-if="data.account.lastError" :class="$style.err">最後の取得のエラー: {{ data.account.lastError }}</div>
					<div v-if="data.account.gapDetectedAt" :class="$style.warn">取りこぼしがあります(<MkTime :time="data.account.gapDetectedAt"/>に検出)</div>
				</template>
				<div>保存済みのポスト: <b>{{ data.posts.total }}</b> 件(非表示 {{ data.posts.hidden }} 件、Xで削除済み {{ data.posts.deleted }} 件)</div>
				<div v-if="data.protected" :class="$style.warn" data-testid="x-admin-protected">
					<i class="ti ti-lock"></i> 鍵アカウントのため、ポストをモデレーター以外に隠しています。公開に戻ったと分かったら表示に戻ります
				</div>
				<div v-if="data.blocked" :class="$style.err">
					<i class="ti ti-ban"></i> 取得を止めています(<MkTime :time="data.blocked.blockedAt"/>)<template v-if="data.blocked.reason">。理由: {{ data.blocked.reason }}</template>
				</div>
				<div v-if="data.handle" :class="$style.buttons">
					<MkButton v-if="data.blocked" :disabled="busy" @click="unblock">取得を再開する</MkButton>
					<MkButton v-else danger :disabled="busy" @click="block">取得を止める</MkButton>
				</div>
			</div>
		</MkFolder>

		<MkFolder :defaultOpen="true">
			<template #label>購読者</template>
			<template #suffix>{{ data.account?.subscribers ?? 0 }} 人</template>
			<div v-if="subscribers.length === 0" :class="$style.muted">購読している人はいません。</div>
			<ul v-else :class="$style.list">
				<li v-for="s in subscribers" :key="s.userId" :class="$style.row" data-testid="x-admin-subscriber">
					<template v-if="users.get(s.userId)">
						<MkAvatar :user="users.get(s.userId)!" :class="$style.userAvatar" link preview/>
						<div :class="$style.who">
							<MkUserName :user="users.get(s.userId)!" :nowrap="true"/>
							<span :class="$style.muted">@{{ users.get(s.userId)!.username }}</span>
						</div>
					</template>
					<div v-else :class="[$style.who, $style.muted]">削除されたユーザー({{ s.userId }})</div>
					<span :class="$style.muted"><MkTime :time="s.subscribedAt"/></span>
					<MkButton small danger :disabled="busy" @click="removeSubscriber(s.userId)">外す</MkButton>
				</li>
			</ul>
			<MkButton v-if="more" :class="$style.more" :disabled="busy" @click="loadSubscribers(false)">もっと見る</MkButton>
		</MkFolder>
	</div>
</div>
</template>

<script lang="ts" setup>
import { computed, ref, watch } from 'vue';
import XMedia from './XMedia.vue';
import { XMirrorApiError, api, profilePath } from './api.js';
import { allTimelineItems, badgeItems, blockAccount, setAllTimeline, unblockAccount } from './moderation.js';
import type { AllTimeline, Badge, Block, XProfile } from './api.js';
import type { PluginUser } from '@/plugin-api.js';
import { MkA, MkAvatar, MkButton, MkFolder, MkLoading, MkSelect, MkTime, MkUserName, alert, confirm, getUsers } from '@/plugin-api.js';

const props = defineProps<{ xUserId: string }>();

type AccountDetail = {
	xUserId: string;
	handle: string;
	status: 'pending' | 'approved' | 'rejected';
	displayName?: string;
	requestedBy: string;
	subscribers: number;
	createdAt: string;
	lastPolledAt?: string;
	gapDetectedAt?: string;
	lastError?: string;
	reviewedAt?: string;
	reviewedBy?: string;
	allTimeline: AllTimeline;
};

type AccountResponse = {
	xUserId: string;
	handle: string;
	account?: AccountDetail;
	profile?: XProfile;
	// 最後に分かった鍵の状態 (#158)。アカウントが見つからなくなっても残る。
	protected?: boolean;
	blocked?: Block;
	// 購読しているアカウントだけ。今のバッジと、それが「すべて」に出す条件に入っているか。
	badge?: Badge;
	badgeInAllTimeline?: boolean;
	posts: { total: number; hidden: number; deleted: number };
};

type Subscriber = { userId: string; subscribedAt: string };

const pageSize = 50;

const data = ref<AccountResponse | null>(null);
const error = ref<string | null>(null);
const busy = ref(false);
const subscribers = ref<Subscriber[]>([]);
const more = ref(false);
const users = ref(new Map<string, PluginUser>());
const requester = computed(() => data.value?.account ? users.value.get(data.value.account.requestedBy) : undefined);

const statusLabel = computed(() => {
	switch (data.value?.account?.status) {
		case 'approved': return '購読中';
		case 'pending': return '承認待ち';
		case 'rejected': return '却下';
		default: return '';
	}
});

const badgeLabel = computed(() => badgeItems.find(b => b.value === data.value?.badge)?.label ?? '');

async function resolveUsers(ids: string[]): Promise<void> {
	const missing = [...new Set(ids)].filter(id => id !== '' && !users.value.has(id));
	if (missing.length === 0) return;
	const found = await getUsers(missing).catch(() => []);
	const next = new Map(users.value);
	for (const u of found) next.set(u.id, u);
	users.value = next;
}

async function loadAccount(): Promise<void> {
	try {
		const res = await api<AccountResponse>('admin/account', { xUserId: props.xUserId });
		data.value = res;
		error.value = null;
		if (res.account) await resolveUsers([res.account.requestedBy]);
	} catch (err) {
		error.value = err instanceof XMirrorApiError && err.status === 404 ? 'このXアカウントの記録はありません' : '読み込めませんでした';
	}
}

async function loadSubscribers(first: boolean): Promise<void> {
	const offset = first ? 0 : subscribers.value.length;
	const res = await api<{ subscribers: Subscriber[] }>('admin/account/subscribers', { xUserId: props.xUserId, offset });
	await resolveUsers(res.subscribers.map(s => s.userId));
	subscribers.value = first ? res.subscribers : [...subscribers.value, ...res.subscribers];
	more.value = res.subscribers.length === pageSize;
}

async function reload(): Promise<void> {
	await loadAccount();
	if (data.value != null) await loadSubscribers(true).catch(() => undefined);
}

async function withBusy(fn: () => Promise<unknown>): Promise<void> {
	busy.value = true;
	try {
		await fn();
	} finally {
		busy.value = false;
	}
}

async function review(approve: boolean): Promise<void> {
	await withBusy(async () => {
		try {
			await api('admin/review', { xUserId: props.xUserId, approve });
		} catch {
			void alert({ type: 'error', text: '変更できませんでした' });
		}
		await reload();
	});
}

async function changeAllTimeline(value: AllTimeline): Promise<void> {
	if (value === data.value?.account?.allTimeline) return;
	await withBusy(async () => {
		await setAllTimeline(props.xUserId, value);
		await loadAccount();
	});
}

async function block(): Promise<void> {
	const handle = data.value?.handle;
	if (!handle) return;
	await withBusy(async () => { if (await blockAccount(handle)) await reload(); });
}

async function unblock(): Promise<void> {
	const handle = data.value?.handle;
	if (!handle) return;
	await withBusy(async () => { if (await unblockAccount(handle, data.value?.blocked)) await reload(); });
}

async function removeSubscriber(userId: string): Promise<void> {
	const u = users.value.get(userId);
	const name = u ? `@${u.username}${u.host ? `@${u.host}` : ''}` : userId;
	if (!await confirm({ type: 'warning', title: '購読を外す', text: `${name} の @${data.value?.handle ?? ''} の購読を外します。本人には通知されません。`, okText: '外す' })) return;
	await withBusy(async () => {
		try {
			await api('admin/account/subscribers/remove', { xUserId: props.xUserId, userId });
		} catch {
			void alert({ type: 'error', text: '外せませんでした' });
		}
		await reload();
	});
}

watch(() => props.xUserId, () => {
	data.value = null;
	error.value = null;
	subscribers.value = [];
	void reload();
}, { immediate: true });
</script>

<style lang="scss" module>
.muted {
	color: var(--MI_THEME-fgTransparentWeak);
	font-size: 0.9em;
}

.head {
	display: flex;
	align-items: center;
	gap: 12px;
	padding: 16px;
}

.avatar {
	width: 56px;
	height: 56px;
	flex-shrink: 0;
}

.names {
	display: flex;
	flex-direction: column;
	gap: 2px;
	min-width: 0;
}

.link {
	color: var(--MI_THEME-link);
}

.user {
	display: flex;
	align-items: center;
	gap: 6px;
}

.userAvatar {
	width: 28px;
	height: 28px;
	flex-shrink: 0;
}

.buttons {
	display: flex;
	gap: 8px;
	flex-wrap: wrap;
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
}

.more {
	margin: 8px auto 0;
}

.err {
	color: var(--MI_THEME-error);
	font-size: 0.9em;
}

.warn {
	color: var(--MI_THEME-warn);
	font-size: 0.9em;
}
</style>
