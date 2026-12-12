<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<template>
<article v-if="state !== 'visible' && post.text === '' && !isModerator" :class="[$style.root, $style.gone, { [$style.inner]: inner }]">
	<template v-if="state === 'hidden'"><i class="ti ti-eye-off"></i> このポストはモデレーターによって非表示にされています</template>
	<template v-else><i class="ti ti-trash"></i> このポストは削除されました</template>
</article>
<article v-else :class="[$style.root, { [$style.inner]: inner, [$style.detailed]: detailed }]" :data-x-post="post.id">
	<div v-if="state === 'deleted'" :class="$style.modNote"><i class="ti ti-shield"></i> 削除済み(モデレーターにだけ表示)</div>
	<div v-else-if="state === 'hidden'" :class="$style.modNote">
		<!-- 改行が空白にならないよう、注記は同じ行に続ける。 -->
		<i class="ti ti-shield"></i> 非表示(モデレーターにだけ表示)<template v-if="post.contentPurged">。取得を止めたときに中身を消しました。表示に戻すと、Xから取り直します</template>
	</div>
	<div v-if="post.repostedBy && !inner" :class="$style.repostedBy" data-testid="x-post-reposted-by">
		<i class="ti ti-repeat"></i>
		<MkA :to="profilePath(post.repostedBy.handle)">@{{ post.repostedBy.handle }}</MkA>
		がリポスト
	</div>
	<div v-if="post.replyToHandle && !inner && !hideReplyTo" :class="$style.replyTo">
		<i class="ti ti-arrow-back-up"></i>
		<MkA v-if="post.replyToId" :to="postPath(post.replyToId)">@{{ post.replyToHandle }}</MkA>
		<span v-else>@{{ post.replyToHandle }}</span>
		への返信
	</div>
	<div :class="$style.article">
		<div :class="[$style.avatar, { [$style.avatarSmall]: inner }]">
			<MkA :to="profilePath(post.author.screenName)" :class="$style.authorLink" :aria-label="`${post.author.name} のプロフィール`">
				<XMedia :path="post.author.avatarUrl" round>{{ post.author.name.slice(0, 1) }}</XMedia>
			</MkA>
		</div>
		<div :class="$style.main">
			<header :class="$style.header">
				<MkA :to="profilePath(post.author.screenName)" :class="$style.authorName">
					<span :class="$style.name">{{ post.author.name }}</span>
					<span :class="$style.username">@{{ post.author.screenName }}</span>
				</MkA>
				<span :class="$style.xBadge" title="Xのポスト"><i class="ti ti-brand-x"></i></span>
				<MkA :to="postPath(post.id)" :class="$style.time"><MkTime :time="post.createdAt"/></MkA>
			</header>

			<div :class="$style.body">
				<!-- 本文は fxtwitter-preview のカードと同じ部品で出す。詳細では全文、一覧では省略する (#91)。 -->
				<FxRichText v-if="post.text !== ''" :text="post.text" :entities="post.textEntities" :truncate="!detailed" :moreTo="postPath(post.id)" :textClass="$style.text" :moreClass="$style.more"/>
				<div v-if="post.photos.length > 0 || post.hasVideo" :class="$style.media">
					<FxMediaGrid :images="images" :videoCount="post.hasVideo ? 1 : 0" :isSensitive="post.sensitive" @open="openPhoto">
						<template #video>
							<a :href="post.url" target="_blank" rel="noopener noreferrer" :class="$style.video">
								<XMedia :path="post.videoThumb"><i class="ti ti-video"></i></XMedia>
								<span :class="$style.play"><i class="ti ti-player-play"></i> Xで再生</span>
							</a>
						</template>
					</FxMediaGrid>
				</div>
				<div v-if="post.quote && !inner && post.quote.id !== hideQuoteOf" :class="$style.quote">
					<XNote :post="post.quote" inner/>
				</div>
			</div>

			<div v-if="!inner" :class="$style.xCounts" title="X上の数">
				<span><i class="ti ti-arrow-back-up"></i> {{ short(post.counts.replies) }}</span>
				<span><i class="ti ti-repeat"></i> {{ short(repostCount) }}</span>
				<span><i class="ti ti-heart"></i> {{ short(post.counts.likes) }}</span>
				<span :class="$style.xLabel">X上の数</span>
			</div>

			<div v-if="!inner && reactionEntries.length > 0" :class="$style.reactions">
				<button
					v-for="[emoji, count] in reactionEntries" :key="emoji"
					class="_button" :class="[$style.reaction, { [$style.reacted]: reactions.mine === emoji }]"
					@click="toggle(emoji)"
				>
					<span :class="$style.reactionEmoji">{{ emoji }}</span><span :class="$style.reactionCount">{{ count }}</span>
				</button>
			</div>

			<footer v-if="!inner" :class="$style.footer">
				<!--
					本体のノートと同じく、リノート・リアクション・その他の3つにする。Xへは返信できないので
					返信のボタンは置かず、リノートのボタンからURLだけのノートと引用を選ばせる。
					詳細へは、本体と同じく右上の時刻から移る。
				-->
				<div :class="$style.popWrap">
					<button
						class="_button" :class="$style.footerButton" title="リノート" data-testid="x-post-renote" aria-haspopup="menu" :aria-expanded="renoteMenuOpen"
						:disabled="busy" @click="renoteMenuOpen = !renoteMenuOpen; picking = false; menuOpen = false"
					>
						<i class="ti ti-repeat"></i><p v-if="reactions.quotes > 0" :class="$style.footerCount">{{ reactions.quotes }}</p>
					</button>
					<div v-if="renoteMenuOpen" :class="[$style.pop, $style.menu, $style.menuStart]" role="menu">
						<button class="_button" :class="$style.menuItem" role="menuitem" data-testid="x-post-renote-url" @click="renoteMenuOpen = false; renote()"><i class="ti ti-repeat"></i> リノート</button>
						<button class="_button" :class="$style.menuItem" role="menuitem" data-testid="x-post-quote" @click="renoteMenuOpen = false; quoting = true"><i class="ti ti-quote"></i> 引用</button>
					</div>
				</div>
				<div :class="$style.popWrap">
					<button class="_button" :class="$style.footerButton" title="リアクション(Elythia内だけ)" @click="picking = !picking; menuOpen = false; renoteMenuOpen = false">
						<i class="ti ti-plus"></i><p v-if="reactionTotal > 0" :class="$style.footerCount">{{ reactionTotal }}</p>
					</button>
					<div v-if="picking" :class="$style.pop">
						<button v-for="emoji in quickReactions" :key="emoji" class="_button" :class="$style.pick" @click="toggle(emoji)">{{ emoji }}</button>
					</div>
				</div>
				<div :class="$style.popWrap">
					<button class="_button" :class="$style.footerButton" title="その他" @click="menuOpen = !menuOpen; picking = false; renoteMenuOpen = false">
						<i class="ti ti-dots"></i>
					</button>
					<div v-if="menuOpen" :class="[$style.pop, $style.menu]">
						<MkA :to="postPath(post.id)" :class="$style.menuItem"><i class="ti ti-info-circle"></i> 詳細</MkA>
						<a :href="post.url" target="_blank" rel="noopener noreferrer" :class="$style.menuItem"><i class="ti ti-external-link"></i> Xで開く</a>
						<button class="_button" :class="$style.menuItem" @click="copyLink()"><i class="ti ti-link"></i> リンクをコピー</button>
						<template v-if="isModerator && state !== 'deleted'">
							<button v-if="state === 'visible'" class="_button" :class="[$style.menuItem, $style.danger]" data-testid="x-post-hide" @click="setHidden(true)"><i class="ti ti-eye-off"></i> 非表示にする(モデレーター)</button>
							<button v-else class="_button" :class="$style.menuItem" data-testid="x-post-unhide" @click="setHidden(false)"><i class="ti ti-eye"></i> 表示に戻す(モデレーター)</button>
						</template>
					</div>
				</div>
			</footer>

			<div v-if="quoting" :class="$style.quoteForm">
				<textarea v-model="quoteText" :class="$style.textarea" placeholder="ひとこと添えてノート(Xのリンクは自動で付きます)" rows="3"></textarea>
				<div :class="$style.quoteButtons">
					<button class="_button" :class="$style.cancel" @click="quoting = false">やめる</button>
					<button class="_button" :class="$style.submit" :disabled="busy || quoteText.trim() === ''" @click="renote(quoteText)">ノート</button>
				</div>
			</div>
			<div v-if="done" :class="$style.done"><i class="ti ti-check"></i> {{ done }}</div>
			<div v-if="error" :class="$style.error">{{ error }}</div>
		</div>
	</div>
</article>
</template>

<script lang="ts" setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue';
// 画像の並べ方は fxtwitter-preview と揃える(x-mirror は preview を必須にしている)。
import FxMediaGrid from '../../fxtwitter-preview/frontend/FxMediaGrid.vue';
import FxRichText from '../../fxtwitter-preview/frontend/FxRichText.vue';
import XMedia from './XMedia.vue';
import { XMirrorApiError, api, fetchMediaBlob, openMedia, postPath, profilePath, quickReactions, shortCount as short, viewer } from './api.js';
import type { FxRenderedImage } from '../../fxtwitter-preview/frontend/FxMediaGrid.vue';
import type { LocalReactions, XPost } from './api.js';
import { MkA, MkTime } from '@/plugin-api.js';

// hideQuoteOf: 引用先がこのIDのときは埋め込みを出さない(詳細画面で、引用元の一覧に並べるとき)。
const props = defineProps<{ post: XPost; inner?: boolean; detailed?: boolean; hideReplyTo?: boolean; hideQuoteOf?: string }>();
// 作ったリノート・引用を知らせる。詳細の画面は、これを受けて反応の一覧にその場で足す。
const emit = defineEmits<{ renoted: [created: { noteId: string; kind: 'renote' | 'quote' }] }>();

// Xのリポストの数は、fxtwitter-preview のカードと同じくリポストと引用を足して出す
// (同じポストで、カードとこの画面の数がずれないように)。
const repostCount = computed(() => Math.max(0, props.post.counts.reposts) + Math.max(0, props.post.counts.quotes));
const reactions = ref<LocalReactions>(props.post.reactions ?? { counts: {}, quotes: 0 });
const picking = ref(false);
const menuOpen = ref(false);
const quoting = ref(false);
const renoteMenuOpen = ref(false);
const quoteText = ref('');
const busy = ref(false);
const done = ref<string | null>(null);
const error = ref<string | null>(null);

const reactionEntries = computed(() => Object.entries(reactions.value.counts).filter(([, n]) => n > 0).sort((a, b) => b[1] - a[1]));
const reactionTotal = computed(() => reactionEntries.value.reduce((sum, [, n]) => sum + n, 0));

// 画像は認証付きで取り、Blob を保持して、開くときはホストのビューアに渡す。
const blobs = ref<(Blob | null)[]>([]);
const urls = ref<(string | null)[]>([]);
const loading = ref(true);
const controller = new AbortController();

function release(): void {
	for (const u of urls.value) if (u != null) URL.revokeObjectURL(u);
}

// 一覧で見えるのは6枚目まで(FxMediaGrid)。残りは画像を開いたときに読む。
const VISIBLE_PHOTOS = 6;
// 続きの読み込みは1回だけにする(続けて押されても二重に取りに行かない)。
// immediate の watch から触るので、watch より前に宣言する。
let rest: Promise<void> | null = null;
// 拡大用の原寸。一覧では開いたときに初めて読み、1回だけ取りに行く。
let originals: Promise<(Blob | null)[]> | null = null;

// 一覧では縮小版(name=small)を並べ、詳細では原寸を並べる。拡大して見るときは
// どちらでも原寸を使う(openPhoto)。
function gridUrl(p: XPost['photos'][number]): string {
	return props.detailed ? p.url : (p.thumbUrl ?? p.url);
}

async function loadPhotos(from: number, to: number): Promise<void> {
	const targets = props.post.photos.slice(from, to);
	const got = await Promise.all(targets.map(p => fetchMediaBlob(gridUrl(p), controller.signal)));
	const nextBlobs = [...blobs.value];
	const nextUrls = [...urls.value];
	got.forEach((blob, i) => {
		nextBlobs[from + i] = blob;
		nextUrls[from + i] = blob != null ? URL.createObjectURL(blob) : null;
	});
	blobs.value = nextBlobs;
	urls.value = nextUrls;
}

watch(() => props.post.photos.map(p => p.url).join('\n'), async () => {
	release();
	rest = null;
	originals = null;
	blobs.value = [];
	urls.value = [];
	loading.value = true;
	await loadPhotos(0, VISIBLE_PHOTOS);
	loading.value = false;
}, { immediate: true });

onBeforeUnmount(() => {
	controller.abort();
	release();
});

const images = computed<FxRenderedImage[]>(() => props.post.photos.map((p, index) => ({
	index,
	src: urls.value[index] ?? null,
	alt: p.alt ?? '',
	state: urls.value[index] != null ? undefined : loading.value ? 'loading' : 'unreachable',
	width: p.width,
	height: p.height,
})));

async function openPhoto(index: number): Promise<void> {
	let full: (Blob | null)[];
	if (props.detailed) {
		if (blobs.value.length < props.post.photos.length) {
			rest ??= loadPhotos(blobs.value.length, props.post.photos.length);
			await rest;
		}
		full = blobs.value;
	} else {
		originals ??= Promise.all(props.post.photos.map(p => fetchMediaBlob(p.url, controller.signal)));
		full = await originals;
	}
	const items = full.flatMap((blob, i) => (blob != null ? [{ id: String(i), type: 'image' as const, blob, width: props.post.photos[i].width ?? null, height: props.post.photos[i].height ?? null }] : []));
	void openMedia(items, String(index));
}

async function toggle(emoji: string): Promise<void> {
	picking.value = false;
	const before = { ...reactions.value, counts: { ...reactions.value.counts } };
	const next = { ...before, counts: { ...before.counts } };
	if (before.mine != null) next.counts[before.mine] = (next.counts[before.mine] ?? 1) - 1;
	const removing = before.mine === emoji;
	if (!removing) next.counts[emoji] = (next.counts[emoji] ?? 0) + 1;
	next.mine = removing ? undefined : emoji;
	reactions.value = next;
	try {
		if (removing) {
			await api('unreact', { postId: props.post.id });
		} else {
			await api('react', { postId: props.post.id, reaction: emoji });
		}
	} catch {
		reactions.value = before;
		error.value = 'リアクションできませんでした';
	}
}

async function renote(text?: string): Promise<void> {
	busy.value = true;
	error.value = null;
	try {
		const created = await api<{ noteId: string; kind: 'renote' | 'quote' }>('renote', { postId: props.post.id, text: text?.trim() ?? '' });
		emit('renoted', created);
		reactions.value = { ...reactions.value, quotes: reactions.value.quotes + 1 };
		done.value = text ? '引用しました' : 'リノートしました';
		quoteText.value = '';
		quoting.value = false;
	} catch {
		error.value = 'ノートできませんでした';
	} finally {
		busy.value = false;
	}
}

// モデレーターの操作。結果はこの表示にだけ反映し、一覧は読み直さない。
const state = ref<XPost['state']>('visible');
watch(() => props.post.state, v => { state.value = v; }, { immediate: true });
const isModerator = ref(false);
void viewer().then(v => { isModerator.value = v?.moderator === true; });

async function setHidden(hidden: boolean): Promise<void> {
	menuOpen.value = false;
	try {
		await api('admin/posts/visibility', { postId: props.post.id, hidden });
		state.value = hidden ? 'hidden' : 'visible';
		// 取得を止めたときに中身を消したポストは、サーバーが取り直してから戻す。
		// 手元の表示は空のままなので、開き直すよう伝える。
		const emptied = !hidden && props.post.contentPurged === true;
		done.value = hidden ? '非表示にしました' : emptied ? '中身を取り直して表示に戻しました。開き直すと出ます' : '表示に戻しました';
	} catch (err) {
		const reasons: Record<string, string> = {
			ACCOUNT_BLOCKED: '作者の取得を止めているため、中身を取り直せません。取得を再開してから戻してください',
			NO_SUCH_POST: 'Xでこのポストが見つからないため、表示に戻せません',
			FETCH_UNAVAILABLE: 'いまは中身を取り直せないため、表示に戻せません。しばらくしてからやり直してください',
		};
		error.value = (err instanceof XMirrorApiError ? reasons[err.code] : undefined) ?? '変更できませんでした';
	}
}

async function copyLink(): Promise<void> {
	menuOpen.value = false;
	try {
		await navigator.clipboard.writeText(props.post.url);
		done.value = 'リンクをコピーしました';
	} catch {
		error.value = 'コピーできませんでした';
	}
}
</script>

<style lang="scss" module>
// 本体のノート(MkNote)の寸法に合わせる。
.root {
	position: relative;
	padding: 28px 32px;
	font-size: 1.05em;
	overflow: clip;
	contain: content;

	@container (max-width: 580px) {
		font-size: 0.95em;
		padding: 24px 26px;
	}

	@container (max-width: 500px) {
		font-size: 0.9em;
		padding: 14px 16px;
	}
}

.inner {
	padding: 12px 14px;
	font-size: 0.95em;
	border: solid 1px var(--MI_THEME-divider);
	border-radius: 8px;
}

.detailed {
	box-shadow: inset 0 0 0 2px var(--MI_THEME-accentedBg);
}

.gone {
	color: var(--MI_THEME-fgTransparentWeak);
	font-size: 0.9em;
}

.modNote {
	margin-bottom: 8px;
	font-size: 0.85em;
	color: var(--MI_THEME-error);
}

.repostedBy {
	margin: 0 0 8px 72px;
	font-size: 0.85em;
	color: var(--MI_THEME-renote);

	@container (max-width: 500px) {
		margin-left: 54px;
	}
}

.replyTo {
	margin: 0 0 8px 72px;
	font-size: 0.85em;
	opacity: 0.7;

	@container (max-width: 500px) {
		margin-left: 54px;
	}
}

.article {
	display: flex;
}

.avatar {
	flex-shrink: 0;
	width: 58px;
	height: 58px;
	margin: 0 14px 0 0;
	border-radius: 100%;
	overflow: clip;

	@container (max-width: 580px) {
		width: 50px;
		height: 50px;
	}

	@container (max-width: 500px) {
		width: 46px;
		height: 46px;
		margin-right: 8px;
	}
}

.avatarSmall {
	width: 28px !important;
	height: 28px !important;
	margin-right: 8px;
	font-size: 0.8em;
}

.main {
	flex: 1;
	min-width: 0;
}

.header {
	display: flex;
	align-items: baseline;
	gap: 0.5em;
	white-space: nowrap;
	overflow: hidden;
}

.authorLink {
	display: block;
	width: 100%;
	height: 100%;
	border-radius: 50%;
}

/* 名前と @ユーザー名をまとめてプロフィールへのリンクにする。縮み方は元のまま。 */
.authorName {
	display: flex;
	align-items: baseline;
	gap: 0.5em;
	min-width: 0;
	flex-shrink: 1;
	overflow: hidden;
	color: inherit;
}

.name {
	flex-shrink: 1;
	min-width: 0;
	overflow: hidden;
	text-overflow: ellipsis;
	font-weight: bold;
}

.username {
	flex-shrink: 9999999;
	min-width: 0;
	overflow: hidden;
	text-overflow: ellipsis;
	opacity: 0.7;
}

.xBadge {
	flex-shrink: 0;
	font-size: 0.85em;
	opacity: 0.6;
}

.time {
	flex-shrink: 0;
	margin-left: auto;
	font-size: 0.9em;
	opacity: 0.8;
}

.body {
	margin-top: 4px;
}

.text {
	margin: 0;
	white-space: pre-wrap;
	overflow-wrap: anywhere;
}

.more {
	display: block;
	width: max-content;
	margin-top: 4px;
	color: var(--MI_THEME-accent);
}

.media {
	margin-top: 8px;
}

.video {
	position: relative;
	display: block;
	width: 100%;
	height: 100%;
}

.play {
	position: absolute;
	right: 8px;
	bottom: 8px;
	padding: 4px 10px;
	border-radius: 999px;
	background: rgba(0, 0, 0, 0.6);
	color: #fff;
	font-size: 0.85em;
}

.quote {
	margin-top: 8px;
}

.reactions {
	display: flex;
	flex-wrap: wrap;
	gap: 4px;
	margin: 6px 0 0;
}

.reaction {
	display: inline-flex;
	align-items: center;
	height: 32px;
	padding: 0 8px;
	border-radius: 6px;
	background: var(--MI_THEME-buttonBg);

	&:hover {
		background: var(--MI_THEME-buttonHoverBg);
	}
}

.reacted {
	background: var(--MI_THEME-accentedBg);

	&:hover {
		background: var(--MI_THEME-accentedBg);
	}

	.reactionCount {
		color: var(--MI_THEME-accent);
	}
}

.reactionEmoji {
	font-size: 1.3em;
}

.reactionCount {
	margin-left: 4px;
	font-size: 0.9em;
	line-height: 32px;
}

.footer {
	display: flex;
	align-items: center;
	margin-top: 4px;
}

.footerButton {
	display: inline-flex;
	color: inherit;
	align-items: center;
	padding: 8px;
	opacity: 0.7;
	margin-right: 28px;

	&:hover {
		color: var(--MI_THEME-fgHighlighted);
		opacity: 1;
	}

	@container (max-width: 500px) {
		margin-right: 18px;
	}

	// デッキの細いカラムでも、Xの数が右端からはみ出さないようにする。
	@container (max-width: 360px) {
		margin-right: 8px;
	}
}

.footerCount {
	display: inline;
	margin: 0 0 0 8px;
	opacity: 0.7;
}

.xCounts {
	display: flex;
	gap: 14px;
	margin-top: 6px;
	font-size: 0.8em;
	opacity: 0.55;
	white-space: nowrap;
	overflow: hidden;
}

.xLabel {
	margin-left: auto;
}

.popWrap {
	position: relative;
}

.pop {
	position: absolute;
	z-index: 10;
	bottom: 100%;
	left: 0;
	display: flex;
	gap: 2px;
	padding: 4px;
	border-radius: 10px;
	background: var(--MI_THEME-popup);
	box-shadow: 0 4px 16px rgba(0, 0, 0, 0.2);
}

// リノートのボタンは行の左端にあるので、左端を揃えて開く。.menu の右揃えより
// 後に書いても先に書いても効くよう、2つ重ねて詳しさを上げる。
.menu.menuStart {
	left: 0;
	right: auto;
}

.danger {
	color: var(--MI_THEME-error);
}

.menu {
	flex-direction: column;
	min-width: 180px;
	// 「…」は行の右端にあるので、右端を揃えて内側へ開く(左揃えだと画面の外へはみ出す)。
	left: auto;
	right: 0;
}

.menuItem {
	display: flex;
	align-items: center;
	gap: 8px;
	padding: 8px 12px;
	border-radius: 6px;
	color: var(--MI_THEME-fg);
	text-align: left;
	white-space: nowrap;

	&:hover {
		background: var(--MI_THEME-buttonHoverBg);
	}
}

.pick {
	padding: 4px 6px;
	font-size: 1.3em;
	border-radius: 6px;

	&:hover {
		background: var(--MI_THEME-buttonHoverBg);
	}
}

.quoteForm {
	margin-top: 8px;
}

.textarea {
	box-sizing: border-box;
	width: 100%;
	padding: 8px 10px;
	border: solid 1px var(--MI_THEME-divider);
	border-radius: 8px;
	background: var(--MI_THEME-bg);
	color: var(--MI_THEME-fg);
	font: inherit;
	resize: vertical;
}

.quoteButtons {
	display: flex;
	justify-content: flex-end;
	gap: 8px;
	margin-top: 6px;
}

.cancel {
	padding: 6px 12px;
	border-radius: 999px;
}

.submit {
	padding: 6px 16px;
	border-radius: 999px;
	background: var(--MI_THEME-accent);
	color: var(--MI_THEME-fgOnAccent);

	&:disabled {
		opacity: 0.5;
	}
}

.done {
	margin-top: 6px;
	font-size: 0.85em;
	color: var(--MI_THEME-success);
}

.error {
	margin-top: 6px;
	font-size: 0.85em;
	color: var(--MI_THEME-error);
}
</style>
