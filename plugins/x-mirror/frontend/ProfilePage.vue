<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<template>
<PageWithHeader>
	<!-- 本体のプロフィールと同じく、設定に従って上から引っ張ると読み直す (#94)。 -->
	<component :is="prefs.pullToRefresh.value ? MkPullToRefresh : 'div'" :refresher="refresh">
		<div class="_spacer" style="--MI_SPACER-w: 640px;">
			<MkLoading v-if="data == null && error == null"/>
			<div v-else-if="error" :class="$style.empty">{{ error }}</div>
			<div v-else-if="data" class="_gaps">
				<div class="_panel" :class="$style.card" data-testid="x-profile">
					<div :class="$style.banner">
						<XMedia v-if="p?.bannerUrl" :path="p.bannerUrl"><span></span></XMedia>
						<!-- 誤操作を避けるため、普段使わない操作はこの「…」のメニューにまとめる。 -->
						<!-- メニューは本体のもの (os.popupMenu) を使う (#94)。 -->
						<button
							type="button" class="_button" :class="$style.menuButton" title="その他" aria-haspopup="menu"
							data-testid="x-profile-menu" @click="openMenu($event)"
						>
							<i class="ti ti-dots"></i>
						</button>
					</div>
					<div :class="$style.head">
						<div :class="$style.avatar">
							<XMedia :path="p?.avatarUrl" round>{{ displayName.slice(0, 1) }}</XMedia>
						</div>
						<div :class="$style.actions">
							<button
								v-if="data.state !== 'not_found' && data.state !== 'blocked' && data.blocked == null"
								class="_button" :class="[$style.subscribe, { [$style.subscribed]: data.subscription != null }]"
								:disabled="busy" data-testid="x-profile-subscribe"
								@click="toggleSubscription"
							>
								{{ subscribeLabel }}
							</button>
						</div>
					</div>

					<div :class="$style.body">
						<div :class="$style.names">
							<span :class="$style.name">{{ displayName }}</span>
							<i v-if="p?.verification" :class="['ti ti-circle-check', $style.verified, $style[`verified_${p.verification.type ?? 'individual'}`]]" :title="verifiedLabel"></i>
							<i v-if="p?.protected" class="ti ti-lock" :class="$style.muted" title="鍵アカウント"></i>
						</div>
						<div :class="$style.muted">@{{ p?.screenName ?? data.handle }} <i class="ti ti-brand-x" title="Xのアカウント"></i></div>
						<div v-if="subscribeError" :class="$style.notice" role="alert">{{ subscribeError }}</div>

						<div v-if="data.state === 'blocked'" :class="$style.notice" data-testid="x-profile-blocked">
							このアカウントは、モデレーターが表示を止めています。
						</div>
						<!--
							FxTwitter は実在するアカウントにも一時的に404を返すので、「無い」とは言い切らず、
							開き直すよう案内する (#96)。
						-->
						<div v-else-if="data.state === 'not_found' || data.state === 'unavailable'" :class="$style.notice" data-testid="x-profile-unavailable">
							いまはこのアカウントのプロフィールをXから取得できません。Xが一時的に答えないこともあるので、しばらくしてから開き直してください。このサーバーに取り込み済みのポストだけを表示しています。
							<button class="_button" :class="$style.retry" @click="loadProfile(data.handle)">もう一度読み込む</button>
						</div>
						<div v-else-if="data.stale && data.fetchedAt" :class="$style.notice">
							最新の情報を取得できなかったため、<MkTime :time="data.fetchedAt"/>に取得した情報を表示しています。
						</div>
						<div v-if="data.state !== 'blocked' && data.poll?.failing" :class="$style.notice" data-testid="x-profile-poll-failing">
							<i class="ti ti-alert-triangle"></i> このアカウントの新しいポストを、いまXから取得できていません。自動で取り直します。<template v-if="data.poll.lastPolledAt">(最後に確かめた時刻: <MkTime :time="data.poll.lastPolledAt"/>)</template>
						</div>

						<p v-if="p?.description" :class="$style.description"><template v-for="(part, i) in linkParts(p.description)" :key="i"><a v-if="part.href" :href="part.href" target="_blank" rel="noopener noreferrer" :class="$style.link">{{ part.text }}</a><template v-else>{{ part.text }}</template></template></p>

						<ul v-if="p" :class="$style.facts">
							<li v-if="p.location"><i class="ti ti-map-pin"></i>{{ p.location }}</li>
							<li v-if="p.website"><i class="ti ti-link"></i><a :href="p.website.url" target="_blank" rel="noopener noreferrer" :class="$style.link">{{ p.website.display }}</a></li>
							<li v-if="p.birthday"><i class="ti ti-cake"></i>誕生日: {{ birthdayLabel }}</li>
							<li v-if="p.joinedAt"><i class="ti ti-calendar"></i>{{ monthLabel(p.joinedAt) }}から利用しています</li>
						</ul>

						<div v-if="p" :class="$style.counts">
							<span><b>{{ formatCount(p.following) }}</b> フォロー</span>
							<span><b>{{ formatCount(p.followers) }}</b> フォロワー</span>
							<span><b>{{ formatCount(p.statuses) }}</b> ポスト</span>
						</div>
						<!-- このサーバーで購読している人の数(承認済みのアカウントだけ)。0人のときは出さない。 -->
						<div v-if="(data.subscriberCount ?? 0) > 0" :class="$style.counts" data-testid="x-profile-subscribers">
							<span><b>{{ formatCount(data.subscriberCount ?? 0) }}</b> 人がこのサーバーで購読中</span>
						</div>
						<div v-if="isModerator && data.protected" :class="$style.notice" data-testid="x-profile-protected-mod">
							<i class="ti ti-shield"></i> 鍵アカウントのため、ポストをモデレーター以外に隠しています。公開に戻ったと分かったら表示に戻ります
						</div>
						<div v-if="isModerator && data.blocked" :class="$style.notice" data-testid="x-profile-blocked-mod">
							<i class="ti ti-shield"></i> 取得を止めています(<MkTime :time="data.blocked.blockedAt"/>)<template v-if="data.blocked.reason">。理由: {{ data.blocked.reason }}</template>
						</div>
					</div>
				</div>

				<div class="_panel" :class="$style.listPanel">
					<div :class="$style.tabs" role="tablist">
						<button
							v-for="t in tabs" :key="t.key"
							class="_button" :class="[$style.tab, { [$style.tabActive]: feed === t.key }]"
							role="tab" :aria-selected="feed === t.key" :data-testid="`x-profile-tab-${t.key}`"
							@click="feed = t.key"
						>
							{{ t.label }}
						</button>
					</div>
					<MkLoading v-if="posts == null"/>
					<template v-else>
						<div v-if="!complete" :class="[$style.notice, $style.listNotice]">
							Xから一覧を取得できなかったため、このサーバーに取り込み済みのポストだけを表示しています。
						</div>
						<div v-if="protectedHidden" :class="$style.empty" data-testid="x-profile-protected"><i class="ti ti-lock"></i> 鍵アカウントのため表示していません</div>
						<div v-else-if="posts.length === 0" :class="$style.empty">表示できるポストはありません。</div>
						<XNote v-for="post in posts" :key="post.entryId ?? post.id" :post="post" :class="$style.post"/>
						<div v-if="more" :class="$style.more">
							<!-- 本体のタイムラインと同じく、設定に従って下まで来たら続きを自動で読む (#94)。 -->
							<button v-appear="prefs.infiniteScroll.value ? loadMore : null" class="_button" :class="$style.moreButton" :disabled="loadingMore" @click="loadMore">もっと見る</button>
						</div>
					</template>
				</div>
			</div>
		</div>
	</component>
</PageWithHeader>
</template>

<script lang="ts" setup>
import { computed, ref, watch } from 'vue';
import XMedia from './XMedia.vue';
import XNote from './XNote.vue';
import { XMirrorApiError, api, deniedByRole, linkParts, formatCount, viewer } from './api.js';
import { adminAccountPath, allTimelineItems, blockAccount, setAllTimeline, unblockAccount } from './moderation.js';
import type { AllTimeline, Block, Subscription, XPost, XProfile } from './api.js';
import { MkLoading, MkPullToRefresh, MkTime, PageWithHeader, alert, definePage, popupMenu, timelinePreferences } from '@/plugin-api.js';
import type { MenuItem } from '@/plugin-api.js';

const props = defineProps<{ handle: string }>();

type ProfileResponse = {
	handle: string;
	xUserId?: string;
	state: 'ok' | 'not_found' | 'unavailable' | 'blocked';
	blocked?: Block;
	url: string;
	profile?: XProfile;
	fetchedAt?: string;
	stale?: boolean;
	poll?: { failing: boolean; lastPolledAt?: string };
	subscription?: Subscription;
	subscriberCount?: number;
	// 最後に分かった鍵の状態 (#158)。アカウントが見つからなくなっても残る。
	protected?: boolean;
	// モデレーターにだけ返る、「すべて」のタイムラインへの出し方 (#169)。購読の無いアカウントには無い。
	allTimeline?: AllTimeline;
};
type Feed = 'posts' | 'replies' | 'media';

const data = ref<ProfileResponse | null>(null);
const error = ref<string | null>(null);
const busy = ref(false);
const subscribeError = ref<string | null>(null);
const p = computed(() => data.value?.profile);

// プロフィールが取れないときは、手元のポストの作者名で代える。
const displayName = computed(() => p.value?.name ?? posts.value?.find(x => x.author.screenName.toLowerCase() === data.value?.handle)?.author.name ?? data.value?.handle ?? '');

const subscribeLabel = computed(() => {
	switch (data.value?.subscription?.status) {
		case 'approved': return '購読中';
		case 'pending': return '承認待ち';
		case 'rejected': return '却下されました';
		default: return '購読する';
	}
});

const verifiedLabel = computed(() => {
	switch (p.value?.verification?.type) {
		case 'organization': return '認証済みの組織';
		case 'government': return '認証済みの政府・行政機関';
		default: return '認証済み';
	}
});

const birthdayLabel = computed(() => {
	const b = p.value?.birthday;
	if (b == null) return '';
	return `${b.year ? `${b.year}年` : ''}${b.month}月${b.day}日`;
});

function dayLabel(iso: string): string {
	return new Date(iso).toLocaleDateString('ja-JP', { year: 'numeric', month: 'long', day: 'numeric' });
}

function monthLabel(iso: string): string {
	return new Date(iso).toLocaleDateString('ja-JP', { year: 'numeric', month: 'long' });
}

async function loadProfile(handle: string): Promise<void> {
	try {
		data.value = await api<ProfileResponse>('profile', { handle });
	} catch (err) {
		error.value = deniedByRole(err) ? 'あなたのロールでは、Xのプロフィールを見られません' : err instanceof XMirrorApiError && err.status === 400 ? 'このユーザー名は使えません' : 'プロフィールを読み込めませんでした';
	}
}

async function toggleSubscription(): Promise<void> {
	if (data.value == null) return;
	busy.value = true;
	subscribeError.value = null;
	try {
		if (data.value.subscription != null) {
			await api('unsubscribe', { xUserId: data.value.subscription.xUserId });
		} else {
			await api('subscribe', { handle: data.value.handle });
		}
		await loadProfile(data.value.handle);
	} catch (err) {
		const reasons: Record<string, string> = {
			SUBSCRIPTION_LIMIT: '購読できる数の上限に達しています',
			ACCOUNT_LIMIT: 'このサーバーで購読できるアカウントの数が上限に達しています',
			// 購読は、FxTwitter が一時的に答えないと登録できないことがある (#96)。
			NO_SUCH_ACCOUNT: 'いまはこのアカウントを購読できませんでした。Xが一時的に答えないことがあるので、しばらく経ってから購読し直してください',
			FETCH_UNAVAILABLE: 'いまはこのアカウントを購読できませんでした。Xが一時的に答えないことがあるので、しばらく経ってから購読し直してください',
		};
		subscribeError.value = (err instanceof XMirrorApiError ? reasons[err.code] : undefined) ?? '購読を変更できませんでした';
	} finally {
		busy.value = false;
	}
}

// --- モデレーション ---

const isModerator = ref(false);
void viewer().then(v => { isModerator.value = v?.moderator === true; });
const hasAbout = computed(() => p.value != null && (p.value.about != null || p.value.joinedAt != null || p.value.verification != null));

function openMenu(ev: MouseEvent): void {
	const d = data.value;
	if (d == null) return;
	const items: MenuItem[] = [];
	if (hasAbout.value) items.push({ text: 'このアカウントについて', icon: 'ti ti-info-circle', action: () => { void showAbout(); } });
	items.push({ type: 'a', text: 'Xで開く', icon: 'ti ti-external-link', href: d.url, target: '_blank' });
	if (isModerator.value) {
		items.push({ type: 'divider' });
		if (d.xUserId != null) items.push({ type: 'link', text: 'モデレーション', icon: 'ti ti-shield', to: adminAccountPath(d.xUserId) });
		if (d.xUserId != null && d.allTimeline != null) items.push(allTimelineMenu(d.xUserId));
		items.push(d.blocked
			? { text: '取得を再開する', icon: 'ti ti-player-play', action: () => { void unblock(); } }
			: { text: '取得を止める', icon: 'ti ti-ban', danger: true, action: () => { void block(); } });
	}
	void popupMenu(items, ev.currentTarget);
}

// 印は、メニューを開いたまま選び直しても今の値に付くよう、computed で渡す。
function allTimelineMenu(xUserId: string): MenuItem {
	return {
		type: 'parent',
		text: '「すべて」のタイムライン',
		icon: 'ti ti-filter',
		children: allTimelineItems.map(item => ({
			type: 'radioOption' as const,
			text: item.label,
			active: computed(() => data.value?.allTimeline === item.value),
			action: () => { void changeAllTimeline(xUserId, item.value); },
		})),
	};
}

async function changeAllTimeline(xUserId: string, value: AllTimeline): Promise<void> {
	if (!await setAllTimeline(xUserId, value)) return;
	if (data.value?.xUserId === xUserId) data.value.allTimeline = value;
}

// X の「このアカウントについて」を、本体のダイアログに取れた項目だけ並べる (#94)。
async function showAbout(): Promise<void> {
	const x = p.value;
	if (x == null) return;
	const lines: string[] = [];
	if (x.joinedAt) lines.push(`登録日: ${dayLabel(x.joinedAt)}`);
	if (x.about?.basedIn) lines.push(`アカウントの所在地: ${x.about.basedIn}${x.about.locationAccurate === false ? '(正確でない可能性があります)' : ''}`);
	if (x.about?.source) lines.push(`接続元: ${x.about.source}`);
	if (x.about?.usernameChanges != null) {
		const changes = x.about.usernameChanges === 0 ? 'なし' : `${x.about.usernameChanges}回`;
		lines.push(`ユーザー名の変更: ${changes}${x.about.lastRenamedAt ? `(最後: ${dayLabel(x.about.lastRenamedAt)})` : ''}`);
	}
	if (x.verification) lines.push(`認証: ${verifiedLabel.value}${x.verification.verifiedAt ? `(${monthLabel(x.verification.verifiedAt)}から)` : ''}`);
	await alert({ type: 'info', title: 'このアカウントについて', text: lines.join('\n') });
}

async function reloadAfterModeration(): Promise<void> {
	if (data.value == null) return;
	busy.value = true;
	try {
		await loadProfile(data.value.handle);
		posts.value = null;
		await loadPosts(data.value.handle, feed.value);
	} finally {
		busy.value = false;
	}
}

// モデレーターだけ。聞き方はアカウントのモデレーションの画面と同じ。
async function block(): Promise<void> {
	if (await blockAccount(props.handle)) await reloadAfterModeration();
}

async function unblock(): Promise<void> {
	if (await unblockAccount(props.handle, data.value?.blocked)) await reloadAfterModeration();
}

// --- 3つの一覧 ---

const tabs: { key: Feed; label: string }[] = [
	{ key: 'posts', label: 'ポスト' },
	{ key: 'replies', label: '返信を含むポスト' },
	{ key: 'media', label: 'メディア' },
];
const feed = ref<Feed>('posts');
const posts = ref<XPost[] | null>(null);
const complete = ref(true);
// 鍵アカウントのため、一覧を出さないとき (モデレーター以外。#158)。
const protectedHidden = ref(false);
const more = ref(false);
const loadingMore = ref(false);
const pageSize = 20;
let seq = 0;

async function loadPosts(handle: string, which: Feed, untilId = ''): Promise<void> {
	const mine = ++seq;
	try {
		const res = await api<{ posts: XPost[]; complete: boolean; protected?: boolean }>('profile/posts', { handle, feed: which, untilId });
		if (mine !== seq) return;
		posts.value = untilId === '' ? res.posts : [...(posts.value ?? []), ...res.posts];
		if (untilId === '') {
			complete.value = res.complete;
			protectedHidden.value = res.protected === true;
		}
		more.value = res.posts.length === pageSize;
	} catch {
		if (mine !== seq) return;
		posts.value ??= [];
		complete.value = false;
		if (untilId === '') protectedHidden.value = false;
		more.value = false;
	}
}

const prefs = timelinePreferences();

// 引っ張って読み直す。表示を消さずに入れ替え (消すと MkPullToRefresh ごと作り直されて
// 戻らない)、読めなかったときは今の表示のままにする。
async function refresh(): Promise<void> {
	const handle = props.handle;
	const which = feed.value;
	await Promise.all([
		api<ProfileResponse>('profile', { handle }).then(res => {
			if (props.handle !== handle) return;
			data.value = res;
			// 最初の読み込みで出したエラーは、読み直せたら消す (エラーの方を先に出すため)。
			error.value = null;
		}).catch(() => undefined),
		loadPosts(handle, which),
	]);
}

async function loadMore(): Promise<void> {
	const list = posts.value;
	if (list == null || list.length === 0 || loadingMore.value) return;
	loadingMore.value = true;
	await loadPosts(props.handle, feed.value, list[list.length - 1].entryId ?? list[list.length - 1].id);
	loadingMore.value = false;
}

watch(() => props.handle, handle => {
	data.value = null;
	error.value = null;
	void loadProfile(handle);
}, { immediate: true });

watch([() => props.handle, feed], ([handle, which]) => {
	posts.value = null;
	more.value = false;
	void loadPosts(handle, which);
}, { immediate: true });

definePage(() => ({
	title: data.value ? `${displayName.value} (@${p.value?.screenName ?? data.value.handle})` : 'Xのプロフィール',
	icon: 'ti ti-brand-x',
}));
</script>

<style lang="scss" module>
.card {
	overflow: clip;
	container-type: inline-size;
}

.banner {
	position: relative;
	aspect-ratio: 3 / 1;
	background: var(--MI_THEME-accentedBg);
}

/* ヘッダー画像の上でも見えるよう、半透明の暗い丸にする。 */
.menuButton {
	position: absolute;
	top: 10px;
	right: 10px;
	z-index: 2;
	display: grid;
	place-items: center;
	width: 36px;
	height: 36px;
	padding: 0;
	border: none;
	border-radius: 999px;
	color: #fff;
	background: rgb(0 0 0 / 45%);
	backdrop-filter: blur(4px);
	font-size: 18px;
	cursor: pointer;

	&:focus-visible {
		outline: 2px solid var(--MI_THEME-accent);
		outline-offset: 2px;
	}
}

.menu {
	position: absolute;
	top: 52px;
	right: 10px;
	z-index: 4;
	display: flex;
	flex-direction: column;
	min-width: 220px;
	padding: 6px;
	border-radius: 12px;
	background: var(--MI_THEME-popup);
	box-shadow: 0 4px 16px rgb(0 0 0 / 20%);
}

/*
 * バナーは位置指定の要素なので、そのままだと後に置いた頭の部分より上に描かれ、
 * アイコンの上半分を隠す。頭の部分にも位置と重なりの順を与えて前に出す。
 */
.head {
	position: relative;
	z-index: 1;
	display: flex;
	align-items: flex-end;
	justify-content: space-between;
	padding: 0 16px;
	margin-top: -40px;
}

.avatar {
	width: 84px;
	height: 84px;
	border-radius: 50%;
	overflow: hidden;
	box-shadow: 0 0 0 4px var(--MI_THEME-panel);
	background: var(--MI_THEME-panel);
	font-size: 1.8em;
}

.actions {
	display: flex;
	gap: 8px;
	align-items: center;
	padding-bottom: 4px;
}

.subscribe {
	padding: 7px 16px;
	border-radius: 999px;
	font-weight: bold;
	color: var(--MI_THEME-fgOnAccent);
	background: var(--MI_THEME-accent);

	&:disabled {
		opacity: 0.6;
	}
}

.subscribed {
	color: var(--MI_THEME-accent);
	background: transparent;
	border: solid 1px var(--MI_THEME-accent);
}

.body {
	padding: 10px 16px 14px;
}

.names {
	display: flex;
	align-items: center;
	gap: 6px;
	min-width: 0;
}

.name {
	font-size: 1.25em;
	font-weight: bold;
	overflow: hidden;
	text-overflow: ellipsis;
	white-space: nowrap;
}

.verified {
	color: #1d9bf0;
}

.verified_organization {
	color: #e2b719;
}

.verified_government {
	color: #829aab;
}

.muted {
	color: var(--MI_THEME-fgTransparentWeak);
	font-size: 0.92em;
}

.notice {
	margin-top: 10px;
	padding: 8px 12px;
	border-radius: 8px;
	background: var(--MI_THEME-infoBg, var(--MI_THEME-buttonBg));
	color: var(--MI_THEME-fgTransparentWeak);
	font-size: 0.88em;
}

.retry {
	display: block;
	margin-top: 8px;
	color: var(--MI_THEME-accent);
}

.description {
	margin: 12px 0 0;
	white-space: pre-wrap;
	overflow-wrap: anywhere;
}

.link {
	color: var(--MI_THEME-link);
}

.facts {
	display: flex;
	flex-wrap: wrap;
	gap: 4px 14px;
	margin: 10px 0 0;
	padding: 0;
	list-style: none;
	color: var(--MI_THEME-fgTransparentWeak);
	font-size: 0.92em;

	> li {
		display: flex;
		align-items: center;
		gap: 4px;
		min-width: 0;
		overflow-wrap: anywhere;
	}
}

.counts {
	display: flex;
	flex-wrap: wrap;
	align-items: baseline;
	gap: 4px 14px;
	margin-top: 10px;
	font-size: 0.92em;
	color: var(--MI_THEME-fgTransparentWeak);

	b {
		color: var(--MI_THEME-fg);
	}
}

.listPanel {
	overflow: clip;
	container-type: inline-size;
}

/* 本体のユーザーページのタブと同じく、下線で選択を示す。 */
.tabs {
	display: flex;
	border-bottom: solid 0.5px var(--MI_THEME-divider);
}

.tab {
	flex: 1;
	padding: 12px 4px;
	border-bottom: solid 2px transparent;
	white-space: nowrap;
	font-size: 0.92em;
}

.tabActive {
	border-bottom-color: var(--MI_THEME-accent);
	color: var(--MI_THEME-accent);
	font-weight: bold;
}

.listNotice {
	margin: 10px 16px;
}

.post {
	border-bottom: solid 0.5px var(--MI_THEME-divider);
}

.more {
	padding: 12px;
	text-align: center;
}

.moreButton {
	padding: 8px 20px;
	border-radius: 999px;
	background: var(--MI_THEME-buttonBg);
}

.empty {
	padding: 24px;
	text-align: center;
	color: var(--MI_THEME-fgTransparentWeak);
}

@container (max-width: 380px) {
	.tab {
		font-size: 0.82em;
	}
}
</style>
