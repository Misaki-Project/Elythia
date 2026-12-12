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
						<div :class="$style.muted">@{{ p?.screenName ?? data.handle }}</div>
						<div v-if="subscribeError" :class="$style.notice" role="alert">{{ subscribeError }}</div>

						<div v-if="data.state === 'blocked'" :class="$style.notice" data-testid="x-profile-blocked">
							このアカウントは、モデレーターが表示を止めています。
						</div>
						<!--
							FxTwitter は実在するアカウントにも一時的に404を返すので、「無い」とは言い切らず、
							開き直すよう案内する (#96)。
						-->
						<div v-else-if="data.state === 'not_found' || data.state === 'unavailable'" :class="$style.notice" data-testid="x-profile-unavailable">
							いまはこのアカウントのプロフィールをXから取得できません。Xが一時的に答えないこともあるので、しばらくしてから開き直してください。Elythiaに取り込み済みのポストだけを表示しています。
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
							<span :class="$style.countsNote">X上の数</span>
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
							Xから一覧を取得できなかったため、Elythiaに取り込み済みのポストだけを表示しています。
						</div>
						<div v-if="posts.length === 0" :class="$style.empty">表示できるポストはありません。</div>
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

	<Teleport to="body">
		<div v-if="dialog && data" :class="$style.overlay" @click.self="closeDialog" @keydown.esc="closeDialog">
			<div :class="$style.dialog" role="dialog" aria-modal="true" :aria-labelledby="`x-profile-dialog-${dialog}`" tabindex="-1" data-testid="x-profile-dialog">
				<!-- X の「このアカウントについて」。取れた項目だけを出す。 -->
				<template v-if="dialog === 'about' && p">
					<h3 :id="`x-profile-dialog-about`" :class="$style.dialogTitle"><i class="ti ti-info-circle"></i> このアカウントについて</h3>
					<dl :class="$style.aboutList">
						<template v-if="p.joinedAt">
							<dt>登録日</dt><dd>{{ dayLabel(p.joinedAt) }}</dd>
						</template>
						<template v-if="p.about?.basedIn">
							<dt>アカウントの所在地</dt>
							<dd>{{ p.about.basedIn }}<span v-if="p.about.locationAccurate === false" :class="$style.muted">(正確でない可能性があります)</span></dd>
						</template>
						<template v-if="p.about?.source">
							<dt>接続元</dt><dd>{{ p.about.source }}</dd>
						</template>
						<template v-if="p.about?.usernameChanges != null">
							<dt>ユーザー名の変更</dt>
							<dd>
								{{ p.about.usernameChanges === 0 ? 'なし' : `${p.about.usernameChanges}回` }}
								<span v-if="p.about.lastRenamedAt" :class="$style.muted">(最後: {{ dayLabel(p.about.lastRenamedAt) }})</span>
							</dd>
						</template>
						<template v-if="p.verification">
							<dt>認証</dt>
							<dd>{{ verifiedLabel }}<span v-if="p.verification.verifiedAt" :class="$style.muted">({{ monthLabel(p.verification.verifiedAt) }}から)</span></dd>
						</template>
					</dl>
					<div :class="$style.dialogButtons">
						<MkButton @click="closeDialog">閉じる</MkButton>
					</div>
				</template>

				<!-- モデレーターだけ。止めると、投稿もプロフィールも取りに行かず、表示もしない。 -->
				<template v-else-if="dialog === 'block'">
					<h3 :id="`x-profile-dialog-block`" :class="$style.dialogTitle"><i class="ti ti-ban"></i> @{{ data.handle }} の取得を止める</h3>
					<p :class="$style.muted">権利者からの申し立てなどで、このアカウントの投稿とプロフィールを取得・表示しないようにします。</p>
					<div class="_gaps_s">
						<MkInput v-model="blockReason" :max="500">
							<template #label>理由(モデレーターにだけ表示)</template>
						</MkInput>
						<MkSwitch v-model="blockPurge">
							<template #label>保存済みのポストとプロフィールも削除する</template>
							<template #caption>オンにすると戻せません。オフなら非表示にするだけで、再開すると元に戻ります。</template>
						</MkSwitch>
					</div>
					<div v-if="modError" :class="$style.notice" role="alert">{{ modError }}</div>
					<div :class="$style.dialogButtons">
						<MkButton :disabled="busy" @click="closeDialog">やめる</MkButton>
						<MkButton danger :disabled="busy" data-testid="x-profile-block-confirm" @click="block">{{ blockPurge ? '止めて削除する' : '止める' }}</MkButton>
					</div>
				</template>

				<template v-else-if="dialog === 'unblock'">
					<h3 :id="`x-profile-dialog-unblock`" :class="$style.dialogTitle"><i class="ti ti-player-play"></i> @{{ data.handle }} の取得を再開する</h3>
					<p :class="$style.muted">止めたときに非表示にしたポストも、表示に戻ります(削除したものは戻りません)。</p>
					<div v-if="modError" :class="$style.notice" role="alert">{{ modError }}</div>
					<div :class="$style.dialogButtons">
						<MkButton :disabled="busy" @click="closeDialog">やめる</MkButton>
						<MkButton primary :disabled="busy" data-testid="x-profile-unblock-confirm" @click="unblock">再開する</MkButton>
					</div>
				</template>
			</div>
		</div>
	</Teleport>
</PageWithHeader>
</template>

<script lang="ts" setup>
import { computed, nextTick, ref, watch } from 'vue';
import XMedia from './XMedia.vue';
import XNote from './XNote.vue';
import { XMirrorApiError, api, deniedByRole, linkParts, formatCount, viewer } from './api.js';
import type { Block, Subscription, XPost, XProfile } from './api.js';
import { MkButton, MkInput, MkLoading, MkPullToRefresh, MkSwitch, MkTime, PageWithHeader, definePage, popupMenu, timelinePreferences } from '@/plugin-api.js';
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
type Dialog = 'about' | 'block' | 'unblock';
const dialog = ref<Dialog | null>(null);
const hasAbout = computed(() => p.value != null && (p.value.about != null || p.value.joinedAt != null || p.value.verification != null));
const blockReason = ref('');
const blockPurge = ref(false);
const modError = ref<string | null>(null);

function openMenu(ev: MouseEvent): void {
	const d = data.value;
	if (d == null) return;
	const items: MenuItem[] = [];
	if (hasAbout.value) items.push({ text: 'このアカウントについて', icon: 'ti ti-info-circle', action: () => openDialog('about') });
	items.push({ type: 'a', text: 'Xで開く', icon: 'ti ti-external-link', href: d.url, target: '_blank' });
	if (isModerator.value) {
		items.push({ type: 'divider' });
		items.push(d.blocked
			? { text: '取得を再開する', icon: 'ti ti-player-play', action: () => openDialog('unblock') }
			: { text: '取得を止める', icon: 'ti ti-ban', danger: true, action: () => openDialog('block') });
	}
	void popupMenu(items, ev.currentTarget);
}

function openDialog(which: Dialog): void {
	modError.value = null;
	dialog.value = which;
	void nextTick(() => (window.document.querySelector('[data-testid="x-profile-dialog"]') as HTMLElement | null)?.focus());
}

function closeDialog(): void {
	if (busy.value) return;
	dialog.value = null;
	blockReason.value = '';
	blockPurge.value = false;
}

async function moderate(endpoint: string, params: Record<string, unknown>): Promise<void> {
	if (data.value == null) return;
	busy.value = true;
	modError.value = null;
	try {
		await api(endpoint, params);
		dialog.value = null;
		blockReason.value = '';
		blockPurge.value = false;
		await loadProfile(data.value.handle);
		posts.value = null;
		await loadPosts(data.value.handle, feed.value);
	} catch {
		modError.value = '変更できませんでした';
	} finally {
		busy.value = false;
	}
}

function block(): Promise<void> {
	return moderate('admin/blocks/add', { handle: props.handle, reason: blockReason.value.trim(), purge: blockPurge.value });
}

function unblock(): Promise<void> {
	const b = data.value?.blocked;
	return moderate('admin/blocks/remove', b?.xUserId != null ? { xUserId: b.xUserId } : { handle: props.handle });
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
const more = ref(false);
const loadingMore = ref(false);
const pageSize = 20;
let seq = 0;

async function loadPosts(handle: string, which: Feed, untilId = ''): Promise<void> {
	const mine = ++seq;
	try {
		const res = await api<{ posts: XPost[]; complete: boolean }>('profile/posts', { handle, feed: which, untilId });
		if (mine !== seq) return;
		posts.value = untilId === '' ? res.posts : [...(posts.value ?? []), ...res.posts];
		if (untilId === '') complete.value = res.complete;
		more.value = res.posts.length === pageSize;
	} catch {
		if (mine !== seq) return;
		posts.value ??= [];
		complete.value = false;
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
			if (props.handle === handle) data.value = res;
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
	dialog.value = null;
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

.overlay {
	position: fixed;
	inset: 0;
	z-index: 10000;
	display: grid;
	place-items: center;
	padding: 16px;
	background: rgb(0 0 0 / 50%);
}

.dialog {
	width: min(440px, 100%);
	max-height: calc(100dvh - 32px);
	overflow: auto;
	padding: 18px 20px;
	border-radius: 16px;
	background: var(--MI_THEME-panel);
	color: var(--MI_THEME-fg);
	outline: none;
}

.dialogTitle {
	margin: 0 0 12px;
	font-size: 1.05em;
}

.dialogButtons {
	display: flex;
	justify-content: flex-end;
	gap: 8px;
	margin-top: 16px;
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

.countsNote {
	margin-left: auto;
	font-size: 0.85em;
}

.aboutList {
	display: grid;
	grid-template-columns: max-content 1fr;
	gap: 6px 14px;
	margin: 0;
	font-size: 0.9em;

	dt {
		color: var(--MI_THEME-fgTransparentWeak);
	}

	dd {
		margin: 0;
		overflow-wrap: anywhere;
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
