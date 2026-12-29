<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<template>
<article v-if="state !== 'visible' && post.text === '' && !isModerator" :class="[$style.root, $style.gone, { [$style.inner]: inner }]">
	<template v-if="state === 'hidden' && post.hiddenReason === 'protected'"><i class="ti ti-lock"></i> 鍵アカウントのため表示していません</template>
	<template v-else-if="state === 'hidden'"><i class="ti ti-eye-off"></i> このポストはモデレーターによって非表示にされています</template>
	<template v-else><i class="ti ti-trash"></i> このポストは削除されました</template>
</article>
<article v-else :class="[$style.root, { [$style.inner]: inner, [$style.sub]: sub }]" :data-x-post="post.id">
	<!-- 返信元は、本体のノート (MkNote の MkNoteSub) と同じく上に小さく出す (#94)。保存済みのときだけ。 -->
	<XNote v-if="post.replyTo && !compact && !hideReplyTo" :post="post.replyTo" sub :class="$style.replyParent"/>
	<div v-if="state === 'deleted'" :class="$style.modNote"><i class="ti ti-shield"></i> 削除済み(モデレーターにだけ表示)</div>
	<div v-else-if="state === 'hidden'" :class="$style.modNote">
		<!-- 改行が空白にならないよう、注記は同じ行に続ける。 -->
		<i class="ti ti-shield"></i> 非表示(モデレーターにだけ表示)<template v-if="post.hiddenReason === 'protected'">。鍵アカウントのため隠しています。公開に戻ったと分かったら表示に戻ります</template><template v-if="post.contentPurged">。取得を止めたときに中身を消しました。表示に戻すと、Xから取り直します</template>
	</div>
	<!-- リポストは、本体のノートのリノートと同じ見出しにする (#94)。 -->
	<div v-if="post.repostedBy && !compact" :class="$style.repostedBy" data-testid="x-post-reposted-by">
		<MkA :to="profilePath(post.repostedBy.handle)" :class="$style.repostedByAvatar" :aria-label="`${post.repostedBy.name || post.repostedBy.handle} のプロフィール`">
			<XMedia :path="post.repostedBy.avatarUrl" round>{{ (post.repostedBy.name || post.repostedBy.handle).slice(0, 1) }}</XMedia>
		</MkA>
		<i class="ti ti-repeat" style="margin-right: 4px;"></i>
		<span :class="$style.repostedByText"><MkA :to="profilePath(post.repostedBy.handle)" :class="$style.repostedByName">{{ post.repostedBy.name || `@${post.repostedBy.handle}` }}</MkA>がリポスト</span>
		<MkTime v-if="post.repostedBy.at" :class="$style.repostedByTime" :time="post.repostedBy.at"/>
	</div>
	<div v-if="post.replyToHandle && !post.replyTo && !compact && !hideReplyTo" :class="$style.replyTo">
		<i class="ti ti-arrow-back-up"></i>
		<MkA v-if="post.replyToId" :to="postPath(post.replyToId)">@{{ post.replyToHandle }}</MkA>
		<span v-else>@{{ post.replyToHandle }}</span>
		への返信
	</div>
	<div :class="[$style.article, { [$style.articleDetailed]: detailed }]">
		<div :class="[$style.avatar, { [$style.avatarSmall]: compact }]">
			<MkA :to="profilePath(post.author.screenName)" :class="$style.authorLink" :aria-label="`${post.author.name} のプロフィール`">
				<XMedia :path="post.author.avatarUrl" round>{{ post.author.name.slice(0, 1) }}</XMedia>
			</MkA>
		</div>
		<div :class="$style.main">
			<header :class="$style.header">
				<MkA :to="profilePath(post.author.screenName)" :class="$style.authorName">
					<span :class="$style.name">{{ post.author.name }}</span>
					<!-- Xのアカウントだと分かるよう、IDのとなりにXのロゴを出す (共通の決まり)。 -->
					<span :class="$style.username"><span :class="$style.usernameText">@{{ post.author.screenName }}</span><i class="ti ti-brand-x" :class="$style.xBadge" title="Xのアカウント"></i></span>
				</MkA>
				<MkA v-if="!detailed" :to="postPath(post.id)" :class="$style.time"><MkTime :time="post.createdAt"/></MkA>
			</header>

			<div :class="$style.body">
				<!-- 本文は fxtwitter-preview のカードと同じ部品で出す。詳細では全文、一覧では省略する (#91)。 -->
				<FxRichText v-if="post.text !== ''" :text="post.text" :entities="post.textEntities" :truncate="!detailed" :moreTo="postPath(post.id)" :mentionTo="profilePath" :textClass="$style.text" :moreClass="$style.more"/>
				<!-- 「…」の「翻訳」で訳したものを、本体のノートと同じ部品で本文の下に出す。 -->
				<MkTranslation :translating="translating" :translation="translation"/>
				<div v-if="post.photos.length > 0 || videos.length > 0" :class="$style.media">
					<!-- 画像と動画の並べ方は fxtwitter-preview と同じ (動画も複数)。 -->
					<FxMediaGrid :images="images" :videoCount="videos.length" :isSensitive="post.sensitive" @open="openPhoto">
						<template #video="{ index, revealed }">
							<!-- fxtwitter-preview が nativeProxy のときは、同じ部品でその場で再生する (#95)。 -->
							<FxVideoPreview
								v-if="videoSources[index]"
								:key="`video:${post.id}:${index}`"
								:video="{ provider: 'x', durationMs: videos[index].durationMs }"
								:source="videoSources[index]!"
								:index="index"
								:cachePostId="post.id"
								:contentPostId="post.id"
								target="main"
								:context="videoContext"
								:isSensitive="post.sensitive"
								:revealed="revealed"
							/>
							<a v-else :href="post.url" target="_blank" rel="noopener noreferrer" :class="$style.video">
								<XMedia :path="videos[index].thumb"><i class="ti ti-video"></i></XMedia>
								<span :class="$style.play"><i class="ti ti-player-play"></i> Xで再生</span>
							</a>
						</template>
					</FxMediaGrid>
				</div>
				<!-- コミュニティノートは、詳細では開いて、一覧では閉じて出す (#145)。 -->
				<FxCommunityNote v-if="post.communityNote" :class="$style.communityNote" :note="post.communityNote" :defaultOpen="detailed === true" :translating="noteTranslating" :translation="noteTranslation"/>
				<div v-if="post.quote && !compact && post.quote.id !== hideQuoteOf" :class="$style.quote">
					<XNote :post="post.quote" inner/>
				</div>
			</div>

			<!-- 詳細では、本体のノートの詳細 (MkNoteDetailed) と同じく本文の下に日時を出す (#94)。 -->
			<div v-if="detailed" :class="$style.detailTime">
				<MkTime :time="post.createdAt" mode="detail"/>
				<span :class="$style.detailSource"><i class="ti ti-brand-x"></i> Xのポスト</span>
			</div>
			<div v-if="!compact" :class="$style.xCounts" aria-label="Xでの返信・リポスト・いいねの数">
				<span><i class="ti ti-arrow-back-up"></i> {{ formatCount(post.counts.replies) }}</span>
				<span><i class="ti ti-repeat"></i> {{ formatCount(repostCount) }}</span>
				<span><i class="ti ti-heart"></i> {{ formatCount(post.counts.likes) }}</span>
			</div>

			<!-- リアクションは本体のノートと同じ部品で出す。送り先は provideReactionTarget で差し替える (#92)。 -->
			<MkReactionsViewer
				v-if="!compact"
				:class="$style.reactions"
				:noteId="post.id"
				:reactions="reactions.counts"
				:reactionEmojis="{}"
				:myReaction="reactions.mine ?? null"
				:maxNumber="detailed ? undefined : 16"
			>
				<!-- 本体のタイムラインと同じ数まで出し、残りは詳細で見せる。 -->
				<template #more>
					<MkA :to="postPath(post.id)" :class="$style.reactionOmitted" data-testid="x-post-more-reactions">もっと！</MkA>
				</template>
			</MkReactionsViewer>

			<footer v-if="!compact" :class="$style.footer">
				<!--
					本体のノートと同じく、リノート・リアクション・その他の3つにする。Xへは返信できないので
					返信のボタンは置かず、リノートのボタンからURLだけのノートと引用を選ばせる。
					メニューとリアクションのピッカーは本体のものを使う (#92)。
				-->
				<button
					class="_button" :class="$style.footerButton" title="リノート" data-testid="x-post-renote"
					:disabled="busy" @click="openRenoteMenu($event)"
				>
					<i class="ti ti-repeat"></i><p v-if="reactions.quotes > 0" :class="$style.footerCount">{{ reactions.quotes }}</p>
				</button>
				<button ref="reactButton" class="_button" :class="$style.footerButton" title="リアクション(このサーバー内だけ)" data-testid="x-post-react" @click="toggleReact()">
					<i v-if="reactions.mine != null" class="ti ti-minus" style="color: var(--MI_THEME-accent);"></i>
					<i v-else class="ti ti-plus"></i>
					<p v-if="reactionTotal > 0" :class="$style.footerCount">{{ reactionTotal }}</p>
				</button>
				<button class="_button" :class="$style.footerButton" title="その他" data-testid="x-post-menu" @click="openMenu($event)">
					<i class="ti ti-dots"></i>
				</button>
			</footer>
		</div>
	</div>
</article>
</template>

<script lang="ts" setup>
import { computed, onBeforeUnmount, ref, useTemplateRef, watch } from 'vue';
// 画像の並べ方は fxtwitter-preview と揃える(x-mirror は preview を必須にしている)。
import FxCommunityNote from '../../fxtwitter-preview/frontend/FxCommunityNote.vue';
import FxMediaGrid from '../../fxtwitter-preview/frontend/FxMediaGrid.vue';
import FxRichText from '../../fxtwitter-preview/frontend/FxRichText.vue';
import FxVideoPreview from '../../fxtwitter-preview/frontend/FxVideoPreview.vue';
import XMedia from './XMedia.vue';
import { XMirrorApiError, api, fetchMediaBlob, formatCount, linkKind, linkedPostIds, needsTranslation, openMedia, postPath, profilePath, viewer, xRenoteVisibility, startVideo } from './api.js';
import type { FxRenderedImage } from '../../fxtwitter-preview/frontend/FxMediaGrid.vue';
import type { LocalReactions, Viewer, XPost, XVideo } from './api.js';
import type { FxVideoSource } from '../../fxtwitter-preview/frontend/api.js';
import type { MenuItem, PreviewContext } from '@/plugin-api.js';
import { MkA, MkReactionsViewer, MkTime, MkTranslation, alert, confirmReaction, getUsers, openPostForm, popupMenu, provideReactionTarget, renoteVisibility, showReactionPicker, toast, translationTargetLang, translatorAvailable } from '@/plugin-api.js';

// hideQuoteOf: 引用先がこのIDのときは埋め込みを出さない(詳細画面で、引用元の一覧に並べるとき)。
// sub: 返信元として上に小さく出すとき (MkNoteSub と同じ役割。フッターなどを出さない)。
const props = defineProps<{ post: XPost; inner?: boolean; sub?: boolean; detailed?: boolean; hideReplyTo?: boolean; hideQuoteOf?: string }>();
const compact = computed(() => props.inner === true || props.sub === true);
// 作ったリノート・引用を知らせる。詳細の画面は、これを受けて反応の一覧にその場で足す。
// counted は、ポストの下の数に入るか (ダイレクトは数えない、#102)。
const emit = defineEmits<{ renoted: [created: { noteId: string; kind: 'renote' | 'quote'; counted: boolean }] }>();

// Xのリポストの数は、fxtwitter-preview のカードと同じくリポストと引用を足して出す
// (同じポストで、カードとこの画面の数がずれないように)。
const repostCount = computed(() => Math.max(0, props.post.counts.reposts) + Math.max(0, props.post.counts.quotes));

// 翻訳は本体のノートと同じく「…」のメニューから。サーバーの翻訳 (DeepL) とロールの
// canUseTranslator で使えるときだけ出し、表示の言語と同じ言語のポストには出さない。
const canTranslate = computed(() => translatorAvailable() && needsTranslation(props.post, translationTargetLang()));
const translating = ref(false);
const translation = ref<{ sourceLang: string; text: string } | null>(null);
// コミュニティノートは、言語が分からないので、ノートがあれば訳せるようにする。
const canTranslateNote = computed(() => translatorAvailable() && props.post.communityNote != null);
const noteTranslating = ref(false);
const noteTranslation = ref<{ sourceLang: string; text: string } | null>(null);

async function translateNote(): Promise<void> {
	if (noteTranslating.value || noteTranslation.value != null) return;
	noteTranslating.value = true;
	try {
		noteTranslation.value = await api<{ sourceLang: string; text: string }>('translate', { postId: props.post.id, targetLang: translationTargetLang(), part: 'communityNote' });
	} catch {
		void alert({ type: 'error', text: '翻訳できませんでした' });
	} finally {
		noteTranslating.value = false;
	}
}

async function translate(): Promise<void> {
	if (translating.value || translation.value != null) return;
	translating.value = true;
	try {
		translation.value = await api<{ sourceLang: string; text: string }>('translate', { postId: props.post.id, targetLang: translationTargetLang() });
	} catch {
		void alert({ type: 'error', text: '翻訳できませんでした' });
	} finally {
		translating.value = false;
	}
}

const reactions = ref<LocalReactions>(props.post.reactions ?? { counts: {}, quotes: 0 });
const reactButton = useTemplateRef('reactButton');
const busy = ref(false);

const reactionTotal = computed(() => Object.values(reactions.value.counts).reduce((sum, n) => sum + Math.max(0, n), 0));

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

// 続けて押したときに、サーバーへ押した順に届くよう1つずつ送る。
let sending: Promise<unknown> = Promise.resolve();
let sendSeq = 0;
// サーバーにあると分かっている自分のリアクション。失敗したら、表示をここへ戻す。
let confirmed: string | null = reactions.value.mine ?? null;

// state の自分のリアクションを reaction に替えたもの。
function withMine(state: LocalReactions, reaction: string | null): LocalReactions {
	const next = { ...state, counts: { ...state.counts }, mine: reaction ?? undefined };
	if (state.mine != null) {
		next.counts[state.mine] = (next.counts[state.mine] ?? 1) - 1;
		if (next.counts[state.mine] <= 0) delete next.counts[state.mine];
	}
	if (reaction != null) next.counts[reaction] = (next.counts[reaction] ?? 0) + 1;
	return next;
}

// 自分のリアクションを chosen にする (null なら取り消す)。表示を先に変え、失敗したら戻す。
async function setReaction(chosen: string | null): Promise<void> {
	// ピッカーは `:name:` を返すが、サーバーは `:name@.:` で持つ。送り終わる前にもう1度
	// 押しても同じリアクションと分かるよう、表示も最初からサーバーの形にする。
	const reaction = chosen?.replace(/^:([^@:]+):$/, ':$1@.:') ?? null;
	reactions.value = withMine(reactions.value, reaction);
	const seq = ++sendSeq;
	const postId = props.post.id;
	const sent = sending.then(() => reaction == null ? api('unreact', { postId }) : api('react', { postId, reaction }));
	sending = sent.catch(() => {});
	try {
		await sent;
		confirmed = reaction;
	} catch {
		// 後からまた押していたら、表示は新しい方に任せる。
		if (seq === sendSeq) reactions.value = withMine(reactions.value, confirmed);
		void alert({ type: 'error', text: 'リアクションできませんでした' });
	}
}

// チップを押したときも、本体と同じ流れ(確認など)を通ってここへ来る。
provideReactionTarget({
	create: reaction => setReaction(reaction),
	delete: () => setReaction(null),
	async users(reaction) {
		const list = await api<{ userId: string }[]>('reactions', { postId: props.post.id, reaction, limit: 10 });
		return getUsers(list.map(r => r.userId));
	},
});

// 本体のノートと同じく、リアクションしていれば取り消し、していなければピッカーを開く。
function toggleReact(): void {
	if (reactions.value.mine != null) {
		void setReaction(null);
		return;
	}
	// 本体のノートと同じく、設定で求められていれば付ける前に確かめる。
	void showReactionPicker(reactButton.value, async reaction => {
		if (await confirmReaction(reaction)) void setReaction(reaction);
	});
}

// 本体のノートのリノートのメニューと同じ並び。Xのポストは何度でもリノートでき、
// 「リノート解除」は出さない。取り消すときは、本体で自分のノートとして消す (#93)。
function openRenoteMenu(ev: MouseEvent): void {
	const items: MenuItem[] = [
		{ text: 'リノート', icon: 'ti ti-repeat', action: () => { void renote(); } },
		{ text: '引用', icon: 'ti ti-quote', action: () => { void quote(); } },
	];
	void popupMenu(items, ev.currentTarget);
}

function openMenu(ev: MouseEvent): void {
	const items: MenuItem[] = [];
	// 詳細の画面では「詳細」を出さない(本体のノートの詳細と同じ)。
	if (!props.detailed) items.push({ type: 'link', text: '詳細', icon: 'ti ti-info-circle', to: postPath(props.post.id) });
	items.push(
		{ type: 'a', text: 'Xで開く', icon: 'ti ti-external-link', href: props.post.url, target: '_blank' },
		{ text: 'リンクをコピー', icon: 'ti ti-link', action: () => { void copyLink(); } },
	);
	// 本体のノートのメニューと同じく、リンクの後に「翻訳」を置く。
	if (canTranslate.value) items.push({ text: '翻訳', icon: 'ti ti-language-hiragana', action: () => { void translate(); } });
	if (canTranslateNote.value) items.push({ text: 'コミュニティノートを翻訳', icon: 'ti ti-language-hiragana', action: () => { void translateNote(); } });
	// 鍵アカウントのため隠したポストは、公開に戻ったと分かったときに戻るので、ここからは戻さない (#158)。
	if (isModerator.value && state.value !== 'deleted' && !(state.value === 'hidden' && props.post.hiddenReason === 'protected')) {
		items.push({ type: 'divider' });
		items.push(state.value === 'visible'
			? { text: '非表示にする(モデレーター)', icon: 'ti ti-eye-off', danger: true, action: () => { void setHidden(true); } }
			: { text: '表示に戻す(モデレーター)', icon: 'ti ti-eye', action: () => { void setHidden(false); } });
	}
	void popupMenu(items, ev.currentTarget);
}

// リノートは、XのポストのURLだけのノートを作る。公開範囲と連合なしは、本体のリノートと
// 同じく利用者の設定から決める (#93)。
async function renote(): Promise<void> {
	busy.value = true;
	try {
		const decided = await renoteVisibility('public');
		const visibility = xRenoteVisibility(decided.visibility);
		const created = await api<{ noteId: string; kind: 'renote' | 'quote' }>('renote', { postId: props.post.id, visibility, localOnly: decided.localOnly });
		// 公開範囲はフォロワー限定までなので、いつも数に入る (#102)。
		emit('renoted', { ...created, counted: true });
		reactions.value = { ...reactions.value, quotes: reactions.value.quotes + 1 };
		void toast('リノートしました');
	} catch {
		void alert({ type: 'error', text: 'リノートできませんでした' });
	} finally {
		busy.value = false;
	}
}

// 引用は、本体の投稿フォームをURLを入れた状態で開く。投稿したノートは、サーバーが
// ノートの作成の知らせで反応として数える (#93)。
async function quote(): Promise<void> {
	const posted = await openPostForm({ initialText: `\n\n${props.post.url}`, initialCaret: 'start' });
	// サーバーの記録は投稿の後に別に動くので、読み直さずに投稿したノートを先に出す。
	// このポストへのリンクを含むノートは、公開範囲によらず記録される。数に入れるのは
	// サーバーと同じく、ダイレクト以外 (#102)。
	const linked = posted.filter(n => linkedPostIds(n.text ?? '').includes(props.post.id));
	let counted = 0;
	for (const n of linked) {
		const isCounted = n.visibility !== 'specified';
		if (isCounted) counted++;
		emit('renoted', { noteId: n.id, kind: linkKind(n.text ?? ''), counted: isCounted });
	}
	if (counted > 0) reactions.value = { ...reactions.value, quotes: reactions.value.quotes + counted };
}

// モデレーターの操作。結果はこの表示にだけ反映し、一覧は読み直さない。
const state = ref<XPost['state']>('visible');
watch(() => props.post.state, v => { state.value = v; }, { immediate: true });
const isModerator = ref(false);
const videoPlaybackMode = ref<Viewer['videoPlaybackMode']>(undefined);
void viewer().then(v => {
	isModerator.value = v?.moderator === true;
	videoPlaybackMode.value = v?.videoPlaybackMode;
});

// 動画は、fxtwitter-preview が nativeProxy で、中継できるポストのときだけその場で再生する
// (#95)。ほかの設定では、これまでどおり X で開く。サムネイルと動画は x-mirror の中継から読む。
const videos = computed<XVideo[]>(() => props.post.videos);
const videoSources = computed<(FxVideoSource | null)[]>(() => videos.value.map((v, index) => {
	if (videoPlaybackMode.value !== 'nativeProxy' || !v.available) return null;
	const postId = props.post.id;
	const thumb = v.thumb;
	return {
		poster: thumb == null ? undefined : signal => fetchMediaBlob(thumb, signal),
		video: signal => startVideo(postId, index, signal),
		openViewer: item => openMedia([item], item.id),
	};
}));
// x-mirror の画面は本体のページなので、見せる・見えている・動いているは常に真。
// 見せてよいかの確かめ (センシティブ) は、格子 (FxMediaGrid) が revealed で渡す。
const videoContext = computed<PreviewContext>(() => ({ detail: props.detailed === true, revealed: true, active: true, inViewport: true, source: null }));

async function setHidden(hidden: boolean): Promise<void> {
	try {
		await api('admin/posts/visibility', { postId: props.post.id, hidden });
		state.value = hidden ? 'hidden' : 'visible';
		// 取得を止めたときに中身を消したポストは、サーバーが取り直してから戻す。
		// 手元の表示は空のままなので、開き直すよう伝える。
		const emptied = !hidden && props.post.contentPurged === true;
		void toast(hidden ? '非表示にしました' : emptied ? '中身を取り直して表示に戻しました。開き直すと出ます' : '表示に戻しました');
	} catch (err) {
		const reasons: Record<string, string> = {
			ACCOUNT_BLOCKED: '作者の取得を止めているため、中身を取り直せません。取得を再開してから戻してください',
			NO_SUCH_POST: 'Xでこのポストが見つからないため、表示に戻せません',
			FETCH_UNAVAILABLE: 'いまは中身を取り直せないため、表示に戻せません。しばらくしてからやり直してください',
		};
		void alert({ type: 'error', text: (err instanceof XMirrorApiError ? reasons[err.code] : undefined) ?? '変更できませんでした' });
	}
}

async function copyLink(): Promise<void> {
	try {
		await navigator.clipboard.writeText(props.post.url);
		void toast('リンクをコピーしました');
	} catch {
		void alert({ type: 'error', text: 'コピーできませんでした' });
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

.gone {
	color: var(--MI_THEME-fgTransparentWeak);
	font-size: 0.9em;
}

.modNote {
	margin-bottom: 8px;
	font-size: 0.85em;
	color: var(--MI_THEME-error);
}

// 本体のノートのリノートの見出し (MkNote の .renote) と同じ寸法。
.repostedBy {
	display: flex;
	align-items: center;
	margin: -12px 0 8px;
	line-height: 28px;
	white-space: pre;
	color: var(--MI_THEME-renote);
}

.repostedByAvatar {
	flex-shrink: 0;
	display: inline-block;
	width: 28px;
	height: 28px;
	margin: 0 8px 0 0;
	border-radius: 100%;
	overflow: clip;
}

.repostedByText {
	overflow: hidden;
	flex-shrink: 1;
	text-overflow: ellipsis;
	white-space: nowrap;
}

.repostedByName {
	font-weight: bold;
}

.repostedByTime {
	flex-shrink: 0;
	margin-left: auto;
	font-size: 0.9em;
}

// 返信元 (MkNote の .replyTo と同じく薄く出し、下の余白を詰める)。
.sub {
	padding: 0 0 12px;
	opacity: 0.7;
	font-size: 0.9em;
}

.replyParent {
	margin-bottom: 4px;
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

// 詳細 (MkNoteDetailed と同じ配置): アイコンの横に名前とIDを2段で出し、本文から下は幅いっぱいに出す。
// 引用は同じ部品を中に置くので、子の結合子 (>) で詳細の本体にだけ当てる (子孫で当てると
// 引用の中まで2段の配置になって崩れる)。
.articleDetailed {
	display: grid;
	grid-template-columns: auto 1fr;
	align-items: center;

	> .main {
		display: contents;
	}

	> .main > * {
		grid-column: 1 / -1;
	}

	> .main > .header {
		grid-column: 2;
		flex-direction: column;
		align-items: flex-start;
		gap: 0;
	}

	> .main > .header > .authorName {
		flex-direction: column;
		align-items: flex-start;
		max-width: 100%;
	}

	> .main > .body {
		margin-top: 12px;
	}
}

.detailTime {
	display: flex;
	flex-wrap: wrap;
	gap: 0.5em;
	margin: 12px 0 0;
	font-size: 0.9em;
	opacity: 0.7;
}

.detailSource {
	display: inline-flex;
	align-items: center;
	gap: 4px;

	&::before {
		content: '|';
		margin-right: 0.5em;
	}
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
	display: inline-flex;
	align-items: center;
	gap: 0.3em;
	flex-shrink: 9999999;
	min-width: 0;
	max-width: 100%;
	opacity: 0.7;
}

.usernameText {
	min-width: 0;
	overflow: hidden;
	text-overflow: ellipsis;
}

.xBadge {
	flex-shrink: 0;
	font-size: 0.85em;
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

.communityNote {
	margin-top: 8px;
}

.quote {
	margin-top: 8px;
}

.reactionOmitted {
	display: inline-block;
	margin-left: 8px;
	opacity: .8;
	font-size: 95%;
}

.reactions {
	display: flex;
	flex-wrap: wrap;
	gap: 4px;
	margin: 6px 0 0;
}

// 本体のノート (MkNote) と同じく、ボタンの内側の余白の分だけ下に詰める (#94)。
.footer {
	display: flex;
	align-items: center;
	margin-top: 4px;
	margin-bottom: -14px;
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

// リノートのボタンは行の左端にあるので、左端を揃えて開く。.menu の右揃えより
// 後に書いても先に書いても効くよう、2つ重ねて詳しさを上げる。
</style>
