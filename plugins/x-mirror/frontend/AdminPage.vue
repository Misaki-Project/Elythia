<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<template>
<div class="_spacer" style="--MI_SPACER-w: 760px;">
	<div class="_gaps">
		<MkFolder v-if="fetchStatus" :defaultOpen="true" data-testid="x-fetch-status">
			<template #label>今の1時間の取得</template>
			<div class="_gaps_s">
				<div v-if="!fetchStatus.externalFetchEnabled" :class="$style.muted">外への取得は止めてあります(externalFetchEnabled)。</div>
				<div>新しいポストを見つける取得: <b>{{ fetchStatus.feed.used }}</b> / {{ fetchStatus.feed.perHour }} 回</div>
				<div>返信とプロフィールの取得: <b>{{ fetchStatus.tree.used }}</b> / {{ fetchStatus.tree.perHour }} 回</div>
				<div v-if="fetchStatus.lenderUnavailable" :class="$style.err">fxtwitter-preview に問い合わせられませんでした。借りた数と停止は分かりません。</div>
				<template v-else>
					<div>fxtwitter-preview から借りたポストの取得: <b>{{ fetchStatus.borrowed ?? 0 }}</b> 回</div>
					<div v-if="fetchStatus.pause" :class="$style.err">
						FxTwitter から 429 を受けたため、<MkTime :time="fetchStatus.pause.until" mode="absolute"/> まで、{{ fetchStatus.xApi ? 'FxTwitter からの' : 'すべての' }}取得を止めています({{ fetchStatus.pause.reportedBy }} の報告)。
					</div>
					<div v-else :class="$style.muted">取得は止まっていません。</div>
				</template>
				<template v-if="fetchStatus.xApi">
					<div data-testid="x-api-status">
						X API で読んだポストとアカウント(今月): <b>{{ fetchStatus.xApi.used }}</b> / {{ fetchStatus.xApi.perMonth }} 件
						<span :class="$style.muted">({{ fetchStatus.xApi.mode === 'primary' ? '先に X API を使う' : 'FxTwitter で取れないときに使う' }})</span>
					</div>
					<div v-if="fetchStatus.xApi.used >= fetchStatus.xApi.perMonth" :class="$style.err">今月の上限に達したため、X API は使っていません。</div>
				</template>
				<div v-if="fetchStatus.timelineFallbackUntil" :class="$style.muted">
					FxTwitter の既定のタイムラインが落ちているため、<MkTime :time="fetchStatus.timelineFallbackUntil" mode="absolute"/> まで、返信を含むタイムラインから取り込んでいます。
				</div>
			</div>
		</MkFolder>

		<MkFolder :defaultOpen="true">
			<template #label>承認待ちのアカウント</template>
			<template #suffix>{{ pending.length }}</template>
			<div v-if="pending.length === 0" :class="$style.muted">ありません。</div>
			<ul :class="$style.list">
				<li v-for="a in pending" :key="a.xUserId" :class="$style.row">
					<div :class="$style.who">
						<a :href="`https://x.com/${a.handle}`" target="_blank" rel="noopener noreferrer">@{{ a.handle }}</a>
						<MkA :to="adminAccountPath(a.xUserId)" :class="$style.muted">購読希望 {{ a.subscribers }} 人</MkA>
					</div>
					<button class="_button" :class="$style.approve" @click="review(a.xUserId, true)">承認</button>
					<button class="_button" :class="$style.reject" @click="review(a.xUserId, false)">却下</button>
				</li>
			</ul>
		</MkFolder>

		<MkFolder v-if="settings">
			<template #label>購読と更新の設定</template>
			<div class="_gaps_m">
				<MkSelect v-model="settings.mode" :items="modeItems">
					<template #label>購読の受け付け</template>
				</MkSelect>
				<div :class="$style.muted">
					1人あたりの購読数と、タイムライン・ポスト詳細・プロフィール・購読を使えるかどうかは、ロールのポリシー(「Xアカウントの購読数の上限」など)で決めます。
				</div>
				<div :class="$style.grid">
					<MkInput v-model="settings.maxAccounts" type="number" :min="0" :max="100000">
						<template #label>サーバー全体のアカウント上限</template>
					</MkInput>
					<MkInput v-model="settings.onlineWindowMinutes" type="number" :min="1" :max="1440">
						<template #label>オンラインとみなす時間(分)</template>
					</MkInput>
					<MkInput v-model="settings.activeWindowHours" type="number" :min="1" :max="720">
						<template #label>アクティブとみなす時間(時間)</template>
					</MkInput>
				</div>
				<div :class="$style.grid">
					<MkInput v-model="settings.feedPerHour" type="number" :min="1" :max="10000" :placeholder="String(settings.configDefaults?.feedPerHour ?? '')" data-testid="x-admin-feed-per-hour">
						<template #label>新しいポストを見つける取得(1時間あたりの上限)</template>
						<template #caption>空にすると設定ファイルの値({{ settings.configDefaults?.feedPerHour }} 回)を使います。</template>
					</MkInput>
					<MkInput v-model="settings.treePerHour" type="number" :min="0" :max="10000" :placeholder="String(settings.configDefaults?.treePerHour ?? '')" data-testid="x-admin-tree-per-hour">
						<template #label>返信とプロフィールの取得(1時間あたりの上限)</template>
						<template #caption>空にすると設定ファイルの値({{ settings.configDefaults?.treePerHour }} 回)を使います。上げすぎると FxTwitter から 429 を受けやすくなります。</template>
					</MkInput>
				</div>
				<div>
					<div :class="$style.label">更新の段(上から順に、最初に満たした段の間隔で更新。どれも満たさなければ更新しない)</div>
					<div v-for="(t, i) in settings.tiers" :key="i" :class="$style.tier">
						<span>オンライン</span><input v-model.number="t.minOnline" type="number" min="0" :class="$style.num"/><span>人以上、アクティブ</span>
						<input v-model.number="t.minActive" type="number" min="0" :class="$style.num"/><span>人以上なら</span>
						<input v-model.number="t.intervalMinutes" type="number" min="5" :class="$style.num"/><span>分ごと</span>
						<button class="_button" :class="$style.remove" @click="settings.tiers.splice(i, 1)"><i class="ti ti-x"></i></button>
					</div>
					<button class="_button" :class="$style.addTier" @click="settings.tiers.push({ minOnline: 0, minActive: 1, intervalMinutes: 60 })"><i class="ti ti-plus"></i> 段を足す</button>
				</div>
				<MkButton primary :disabled="saving" @click="save()"><i class="ti ti-check"></i> 保存</MkButton>
				<div v-if="message" :class="$style.muted">{{ message }}</div>
			</div>
		</MkFolder>

		<MkFolder data-testid="x-admin-blocks">
			<template #label>取得を止めたアカウント</template>
			<template #suffix>{{ blocks.length }}</template>
			<div class="_gaps_m">
				<div :class="$style.muted">
					止めたアカウントは、投稿もプロフィールも取りに行かず、利用者には表示しません。権利者からの申し立てなどに使います。
					プロフィールの画面からも止められます。
				</div>
				<div :class="$style.blockForm">
					<MkInput v-model="blockHandle" placeholder="username">
						<template #prefix>@</template>
						<template #label>アカウント</template>
					</MkInput>
					<MkInput v-model="blockReason" :max="500">
						<template #label>理由(モデレーターにだけ表示)</template>
					</MkInput>
				</div>
				<MkSwitch v-model="blockPurge">
					<template #label>保存済みのポストとプロフィールも削除する</template>
					<template #caption>オンにすると戻せません。オフなら非表示にするだけで、再開すると元に戻ります。</template>
				</MkSwitch>
				<MkButton danger :disabled="blockHandle.trim() === ''" @click="block()"><i class="ti ti-ban"></i> 取得を止める</MkButton>
				<div v-if="blockMessage" :class="$style.muted">{{ blockMessage }}</div>
				<ul :class="$style.list">
					<li v-for="b in blocks" :key="b.xUserId ?? `handle:${b.handle}`" :class="$style.row">
						<div :class="$style.who">
							<MkA :to="`/plugin/x-mirror/user/${b.handle}`">@{{ b.handle }}</MkA>
							<span v-if="b.reason" :class="$style.muted">{{ b.reason }}</span>
							<span :class="$style.muted"><MkTime :time="b.blockedAt"/></span>
						</div>
						<button class="_button" :class="$style.approve" @click="unblock(b)">再開</button>
					</li>
				</ul>
			</div>
		</MkFolder>

		<MkFolder>
			<template #label>購読中のアカウント</template>
			<template #suffix>{{ approved.length }}</template>
			<!-- 行を開くと、そのアカウントの購読者とモデレーションの画面へ移る。 -->
			<ul :class="$style.list">
				<li v-for="a in approved" :key="a.xUserId" :class="$style.row" data-testid="x-admin-approved">
					<div :class="$style.who">
						<MkA :to="adminAccountPath(a.xUserId)">@{{ a.handle }}</MkA>
						<span :class="$style.muted">{{ a.subscribers }} 人</span>
						<span v-if="a.lastError" :class="$style.err">{{ a.lastError }}</span>
						<span v-if="a.gapDetectedAt" :class="$style.warn">取りこぼしあり</span>
					</div>
					<span :class="$style.muted"><MkTime v-if="a.lastPolledAt" :time="a.lastPolledAt"/><template v-else>未取得</template></span>
				</li>
			</ul>
		</MkFolder>
	</div>
</div>
</template>

<script lang="ts" setup>
import { computed, onMounted, ref } from 'vue';
import { api } from './api.js';
import { adminAccountPath } from './moderation.js';
import type { Block, Settings } from './api.js';
import { MkA, MkButton, MkFolder, MkInput, MkSelect, MkSwitch, MkTime } from '@/plugin-api.js';

type FetchStatus = {
	externalFetchEnabled: boolean;
	feed: { used: number; perHour: number };
	tree: { used: number; perHour: number };
	borrowed?: number;
	pause?: { until: string; reportedBy: string };
	timelineFallbackUntil?: string;
	lenderUnavailable?: boolean;
	xApi?: { mode: 'fallback' | 'primary'; used: number; perMonth: number; monthStart: string };
};

type Account = { xUserId: string; handle: string; status: string; subscribers: number; lastPolledAt?: string; lastError?: string; gapDetectedAt?: string };

const modeItems: { label: string; value: Settings['mode'] }[] = [
	{ label: '管理者が承認する', value: 'approval' },
	{ label: '誰でも追加できる(上限あり)', value: 'open' },
];

const settings = ref<Settings | null>(null);
const fetchStatus = ref<FetchStatus | null>(null);
const accounts = ref<Account[]>([]);
const saving = ref(false);
const message = ref<string | null>(null);

const pending = computed(() => accounts.value.filter(a => a.status === 'pending'));
const approved = computed(() => accounts.value.filter(a => a.status === 'approved'));

const blocks = ref<Block[]>([]);
const blockHandle = ref('');
const blockReason = ref('');
const blockPurge = ref(false);
const blockMessage = ref<string | null>(null);

async function reload(): Promise<void> {
	const [s, a, b, f] = await Promise.all([
		api<Settings>('admin/settings'),
		api<{ accounts: Account[] }>('admin/accounts', { status: '' }),
		api<{ blocks: Block[] }>('admin/blocks'),
		api<FetchStatus>('admin/fetch-status'),
	]);
	settings.value = s;
	fetchStatus.value = f;
	accounts.value = a.accounts;
	blocks.value = b.blocks;
}

async function block(): Promise<void> {
	blockMessage.value = null;
	try {
		await api('admin/blocks/add', { handle: blockHandle.value.trim(), reason: blockReason.value.trim(), purge: blockPurge.value });
		blockHandle.value = '';
		blockReason.value = '';
		blockPurge.value = false;
		blockMessage.value = '止めました';
		await reload();
	} catch {
		blockMessage.value = '止められませんでした。ユーザー名を確かめてください';
	}
}

// IDで止めたものはIDで、IDの分からないままハンドルで止めたものはハンドルで外す。
async function unblock(b: Block): Promise<void> {
	await api('admin/blocks/remove', b.xUserId != null ? { xUserId: b.xUserId } : { handle: b.handle });
	await reload();
}

async function review(xUserId: string, approve: boolean): Promise<void> {
	await api('admin/review', { xUserId, approve });
	await reload();
}

// 空の入力欄は null (設定ファイルの値を使う) にする。数の入力欄は、空にすると NaN を返す。
function optionalNumber(v: number | null): number | null {
	return v == null || Number.isNaN(v) ? null : v;
}

async function save(): Promise<void> {
	if (settings.value == null) return;
	saving.value = true;
	message.value = null;
	try {
		const { updatedAt: _a, updatedBy: _b, configDefaults: _c, ...body } = settings.value;
		settings.value = await api<Settings>('admin/settings/update', {
			...body,
			maxAccounts: Number(body.maxAccounts),
			onlineWindowMinutes: Number(body.onlineWindowMinutes),
			activeWindowHours: Number(body.activeWindowHours),
			feedPerHour: optionalNumber(body.feedPerHour),
			treePerHour: optionalNumber(body.treePerHour),
		});
		message.value = '保存しました';
		// 上限の表示 (今の1時間の取得) も保存した値に揃える。
		fetchStatus.value = await api<FetchStatus>('admin/fetch-status').catch(() => fetchStatus.value);
	} catch {
		message.value = '保存できませんでした。値を確かめてください';
	} finally {
		saving.value = false;
	}
}

onMounted(() => { void reload(); });
</script>

<style lang="scss" module>
.muted {
	color: var(--MI_THEME-fgTransparentWeak);
	font-size: 0.9em;
}

.blockForm {
	display: grid;
	grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
	gap: 12px;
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
	display: flex;
	gap: 8px;
	align-items: baseline;
	flex-wrap: wrap;

	a {
		color: var(--MI_THEME-link);
	}
}

.approve, .reject {
	padding: 4px 12px;
	border-radius: 999px;
}

.approve {
	background: var(--MI_THEME-accent);
	color: var(--MI_THEME-fgOnAccent);
}

.reject {
	background: var(--MI_THEME-buttonBg);
}

.grid {
	display: grid;
	grid-template-columns: 1fr 1fr;
	gap: 12px;
}

.label {
	margin-bottom: 6px;
	font-size: 0.85em;
}

.tier {
	display: flex;
	align-items: center;
	gap: 6px;
	flex-wrap: wrap;
	padding: 4px 0;
	font-size: 0.9em;
}

.num {
	width: 64px;
	padding: 4px 6px;
	border: solid 1px var(--MI_THEME-divider);
	border-radius: 6px;
	background: var(--MI_THEME-bg);
	color: var(--MI_THEME-fg);
}

.remove {
	padding: 4px;
	opacity: 0.6;
}

.addTier {
	margin-top: 4px;
	font-size: 0.9em;
	color: var(--MI_THEME-link);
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
