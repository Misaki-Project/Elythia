<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<template>
<PageWithHeader>
	<div class="_spacer" style="--MI_SPACER-w: 640px;">
		<MkLoading v-if="detail == null && error == null"/>
		<div v-else-if="error" :class="$style.empty">{{ error }}</div>
		<div v-else-if="detail" class="_gaps">
			<div class="_panel" :class="$style.thread">
				<XNote v-for="a in detail.ancestors" :key="a.id" :post="a" hideReplyTo :class="$style.ancestor"/>
				<XNote :key="detail.post.id" :post="detail.post" detailed :hideReplyTo="detail.ancestors.length > 0" @renoted="onRenoted" @changed="reloadQuotes"/>
				<!-- 上の段で Elythia での反応と X での反応を分け、下の段は本体のノート詳細と同じタブにする。 -->
				<div :class="$style.sides" role="tablist">
					<button
						v-for="sd in sides" :key="sd.key"
						class="_button" :class="[$style.side, { [$style.sideActive]: side === sd.key }]"
						role="tab" :aria-selected="side === sd.key" :data-testid="`x-detail-side-${sd.key}`"
						@click="selectSide(sd.key)"
					>
						<i :class="sd.icon"></i> {{ sd.label }}
					</button>
				</div>
				<div :class="$style.tabs" role="tablist">
					<button
						v-for="t in visibleTabs" :key="t.key"
						class="_button" :class="[$style.tab, { [$style.tabActive]: tab === t.key }]"
						role="tab" :aria-selected="tab === t.key" :data-testid="`x-detail-tab-${t.key}`"
						@click="tab = t.key"
					>
						<i :class="t.icon"></i><span :class="$style.tabLabel">{{ t.label }}</span><span v-if="t.count" :class="$style.tabCount">{{ t.count }}</span>
					</button>
				</div>

				<div v-if="tab === 'quotes'">
					<MkLoading v-if="quoteNotes == null"/>
					<div v-else-if="quoteNotes.length === 0" :class="$style.empty">まだ引用はありません。ポストの下の引用ボタンから話題にできます。</div>
					<MkNote v-for="note in quoteNotes ?? []" :key="note.id" :note="note" :class="$style.quoteNote"/>
					<div v-if="hiddenQuotes > 0" :class="[$style.muted, $style.pad]">表示できない引用やリノートが {{ hiddenQuotes }} 件あります(削除されたか、公開範囲の外です)。</div>
				</div>

				<div v-else-if="tab === 'renotes'" :class="$style.pad">
					<MkLoading v-if="quoteNotes == null"/>
					<div v-else-if="renoters.length === 0" :class="$style.empty">まだリノートはありません。</div>
					<ul v-else :class="$style.userList">
						<li v-for="r in renoters" :key="r.note.userId" :class="$style.userRow">
							<MkAvatar :user="r.note.user" :class="$style.userAvatar" link preview/>
							<MkA :to="`/@${r.note.user.username}`" :class="$style.userName">
								<MkUserName :user="r.note.user" :nowrap="true"/>
								<span :class="$style.muted">@{{ r.note.user.username }}</span>
							</MkA>
							<span v-if="r.count > 1" :class="$style.muted">×{{ r.count }}</span>
							<MkA :to="`/notes/${r.note.id}`" :class="$style.muted"><MkTime :time="r.note.createdAt"/></MkA>
						</li>
					</ul>
				</div>

				<div v-else-if="tab === 'reactions'" :class="$style.pad">
					<div v-if="reactionEntries.length === 0" :class="$style.empty">まだリアクションはありません。</div>
					<template v-else>
						<div :class="$style.reactionTabs">
							<button
								v-for="[emoji, count] in reactionEntries" :key="emoji"
								class="_button" :class="[$style.reactionTab, { [$style.reactionTabActive]: reactionType === emoji }]"
								data-testid="x-detail-reaction-tab"
								@click="reactionType = emoji"
							>
								{{ emoji }}<span :class="$style.reactionTabCount">{{ count }}</span>
							</button>
						</div>
						<MkLoading v-if="reactors == null"/>
						<ul v-else :class="$style.userList">
							<li v-for="r in reactors" :key="r.user.id" :class="$style.userRow">
								<MkAvatar :user="r.user" :class="$style.userAvatar" link preview/>
								<MkA :to="`/@${r.user.username}`" :class="$style.userName">
									<MkUserName :user="r.user" :nowrap="true"/>
									<span :class="$style.muted">@{{ r.user.username }}</span>
								</MkA>
								<span :class="$style.muted"><MkTime :time="r.createdAt"/></span>
							</li>
						</ul>
					</template>
				</div>

				<div v-else-if="tab === 'xReplies' || tab === 'xQuotes'">
					<MkLoading v-if="related == null"/>
					<template v-else>
						<div v-if="relatedNotice" :class="[$style.notice, $style.muted]">
							{{ relatedNotice }}
						</div>
						<div v-if="related.posts.length === 0" :class="$style.empty">{{ tab === 'xReplies' ? 'まだ返信はありません。' : '表示できる引用はありません。' }}</div>
						<XNote v-for="p in related.posts" :key="p.id" :post="p" :hideReplyTo="tab === 'xReplies'" :hideQuoteOf="detail.post.id" :class="$style.relatedPost"/>
						<div :class="[$style.pad, $style.muted]">
							<a :href="detail.post.url" target="_blank" rel="noopener noreferrer" :class="$style.link"><i class="ti ti-external-link"></i> Xですべて見る</a>
						</div>
					</template>
				</div>
			</div>
		</div>
	</div>
</PageWithHeader>
</template>

<script lang="ts" setup>
import { computed, ref, watch } from 'vue';
import XNote from './XNote.vue';
import { api, byEngagement, callCore, deniedByRole, noteGone, shortCount, XMirrorApiError } from './api.js';
import type { XPost } from './api.js';
import { MkA, MkAvatar, MkLoading, MkNote, MkTime, MkUserName, PageWithHeader, definePage } from '@/plugin-api.js';

const props = defineProps<{ postId: string }>();

type Detail = {
	post: XPost;
	ancestors: XPost[];
	localQuotes: { noteId: string; userId: string; kind: 'renote' | 'quote'; createdAt: string }[];
};

const detail = ref<Detail | null>(null);
const error = ref<string | null>(null);

type Side = 'elythia' | 'x';
type TabKey = 'quotes' | 'renotes' | 'reactions' | 'xReplies' | 'xQuotes';
const side = ref<Side>('elythia');
const tab = ref<TabKey>('quotes');
const sides: { key: Side; label: string; icon: string }[] = [
	{ key: 'elythia', label: 'Elythiaでの反応', icon: 'ti ti-messages' },
	{ key: 'x', label: 'Xでの反応', icon: 'ti ti-brand-x' },
];
const firstTab: Record<Side, TabKey> = { elythia: 'quotes', x: 'xReplies' };

function selectSide(next: Side): void {
	if (side.value === next) return;
	side.value = next;
	tab.value = firstTab[next];
}

const reactionEntries = computed(() => Object.entries(detail.value?.post.reactions?.counts ?? {}).filter(([, n]) => n > 0).sort((a, b) => b[1] - a[1]));
// 数は、読み込めたノート(消えたものと見られないものを除く)で数える。読み込む前は記録の数。
const quoteCount = computed(() => quoteNotes.value?.length ?? detail.value?.localQuotes.filter(q => q.kind === 'quote').length ?? 0);
const renoteCount = computed(() => quoteNotes.value == null
	? detail.value?.localQuotes.filter(q => q.kind === 'renote').length ?? 0
	: renoters.value.reduce((sum, r) => sum + r.count, 0));
const reactionCount = computed(() => reactionEntries.value.reduce((sum, [, n]) => sum + n, 0));
// Elythia の側は手元の件数、X の側は X 上の件数(一覧に出るのはその一部)を添える。
const tabs = computed<{ key: TabKey; side: Side; label: string; icon: string; count: string }[]>(() => {
	const xCounts = detail.value?.post.counts;
	const n = (v: number | undefined): string => (v ? shortCount(v) : '');
	return [
		{ key: 'quotes', side: 'elythia', label: 'ポストへの反応', icon: 'ti ti-quote', count: n(quoteCount.value) },
		{ key: 'renotes', side: 'elythia', label: 'リノート', icon: 'ti ti-repeat', count: n(renoteCount.value) },
		{ key: 'reactions', side: 'elythia', label: 'リアクション', icon: 'ti ti-icons', count: n(reactionCount.value) },
		{ key: 'xReplies', side: 'x', label: 'リプライ', icon: 'ti ti-arrow-back-up', count: n(xCounts?.replies) },
		{ key: 'xQuotes', side: 'x', label: '引用', icon: 'ti ti-quote', count: n(xCounts?.quotes) },
	];
});
const visibleTabs = computed(() => tabs.value.filter(t => t.side === side.value));

// X での反応。タブを開いたときに読み、同じポストの間は読み直さない。
type Related = { posts: XPost[]; complete: boolean; fetchedAt?: string };
const relatedCache = new Map<string, Related>();
const related = ref<Related | null>(null);
let relatedSeq = 0;
const relatedNotice = computed(() => {
	if (related.value == null) return null;
	if (tab.value === 'xQuotes') return 'Xの引用は一覧で取得できないため、Elythiaに取り込み済みのポストのうち、このポストを引用しているものだけを表示しています。';
	if (!related.value.complete) return 'Xから返信を取得できなかったため、取り込み済みの分だけを表示しています。';
	return null;
});

async function loadRelated(postId: string, kind: 'replies' | 'quotes'): Promise<void> {
	const key = `${postId}:${kind}`;
	const seq = ++relatedSeq;
	const cached = relatedCache.get(key);
	if (cached != null) {
		related.value = cached;
		return;
	}
	related.value = null;
	let got: Related;
	try {
		got = await api<Related>('related', { postId, kind });
	} catch {
		got = { posts: [], complete: false };
	}
	if (got.complete) relatedCache.set(key, got);
	if (seq === relatedSeq) related.value = got;
}

watch([tab, () => detail.value?.post.id], ([t, postId]) => {
	if (postId == null || (t !== 'xReplies' && t !== 'xQuotes')) return;
	void loadRelated(postId, t === 'xReplies' ? 'replies' : 'quotes');
});

// 引用したノートは本体のノートとして読み、見る人に見えるものだけを並べる。
// 公開範囲の判定は notes/show に任せる(x-mirror 側では持たない)。
type CoreNote = InstanceType<typeof MkNote>['$props']['note'];
type CoreUser = CoreNote['user'];
const quoteNotes = ref<CoreNote[] | null>(null);
// 同じ人のリノートは1人にまとめ、代表には一番新しいノートを使う。
const renoters = ref<{ note: CoreNote; count: number }[]>([]);
const hiddenQuotes = ref(0);

// リアクションのタブは、本体と同じく絵文字ごとに付けた人を並べる。
const reactionType = ref<string | null>(null);
const reactors = ref<{ user: CoreUser; createdAt: string }[] | null>(null);
let reactorsSeq = 0;

async function loadReactors(postId: string, reaction: string): Promise<void> {
	const seq = ++reactorsSeq;
	reactors.value = null;
	try {
		const list = await api<{ userId: string; createdAt: string }[]>('reactions', { postId, reaction });
		const users = list.length === 0 ? [] : await callCore<CoreUser[]>('users/show', { userIds: list.map(r => r.userId) });
		const byId = new Map(users.map(u => [u.id, u]));
		if (seq !== reactorsSeq) return;
		// 退会などで本体から引けない人は出さない。
		reactors.value = list.flatMap(r => {
			const user = byId.get(r.userId);
			return user == null ? [] : [{ user, createdAt: r.createdAt }];
		});
	} catch {
		if (seq === reactorsSeq) reactors.value = [];
	}
}

watch([tab, reactionEntries], () => {
	if (tab.value !== 'reactions') return;
	const kinds = reactionEntries.value.map(([emoji]) => emoji);
	if (reactionType.value == null || !kinds.includes(reactionType.value)) reactionType.value = kinds[0] ?? null;
});
watch([reactionType, () => detail.value?.post.id], ([reaction, postId]) => {
	if (reaction != null && postId != null) void loadReactors(postId, reaction);
});

function escapeRegExp(s: string): string {
	return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

// 反応集は元のポストの下に並ぶので、ノート本文のXのURLは要らない。URLを本文から
// 外せば、リンク・リンクのプレビュー・fxtwitter-preview の埋め込みもまとめて出なくなる。
// 本文を変えるのはこの画面の表示だけで、ノート自体は変えない。
function withoutPostUrl(note: CoreNote, url: string): CoreNote {
	if (note.text == null) return note;
	const pattern = new RegExp(`\\s*${escapeRegExp(url)}(?![0-9A-Za-z_/])(?:\\?[^\\s]*)?`, 'g');
	return { ...note, text: note.text.replace(pattern, '').trim() };
}

async function loadQuotes(postId: string, quotes: Detail['localQuotes'], url: string): Promise<void> {
	quoteNotes.value = null;
	const gone: string[] = [];
	const got = await Promise.all(quotes.map(q => callCore<CoreNote>('notes/show', { noteId: q.noteId }).then(note => ({ note, kind: q.kind })).catch((err: unknown) => {
		if (noteGone(err)) gone.push(q.noteId);
		return null;
	})));
	// 消えていたノートの記録は、サーバーに確かめてもらって消す (#93)。削除の知らせが
	// 届かなかったものが、数に残り続けないようにする。失敗しても表示は続ける。
	if (gone.length > 0) void api('local-quotes/prune', { postId, noteIds: gone }).catch(() => undefined);
	const visible = got.filter((x): x is { note: CoreNote; kind: Detail['localQuotes'][number]['kind'] } => x != null);
	// URLだけのリノートは本文が空になるので、ノートとしてではなく「誰がリノートしたか」で出す。
	// 件数はノートの数のまま。アイコンと「○人」は、同じ人の重複をまとめて数える。
	const byUser = new Map<string, { note: CoreNote; count: number }>();
	for (const { note } of visible.filter(x => x.kind === 'renote')) {
		const current = byUser.get(note.userId);
		if (current == null) {
			byUser.set(note.userId, { note, count: 1 });
		} else {
			current.count++;
			if (note.createdAt > current.note.createdAt) current.note = note;
		}
	}
	renoters.value = [...byUser.values()].sort((a, b) => b.note.createdAt.localeCompare(a.note.createdAt));
	// 反応の多い順(リアクションとリノートの数の和。返信は入れない)、同じなら新しい順 (#93)。
	quoteNotes.value = visible.filter(x => x.kind === 'quote').map(x => withoutPostUrl(x.note, url)).sort(byEngagement);
	hiddenQuotes.value = got.length - visible.length - gone.length;
}

watch(() => props.postId, async id => {
	detail.value = null;
	side.value = 'elythia';
	tab.value = 'quotes';
	related.value = null;
	reactionType.value = null;
	error.value = null;
	try {
		const res = await api<Partial<Detail> & { post: XPost }>('show', { postId: id });
		detail.value = {
			post: res.post,
			ancestors: res.ancestors ?? [],
			localQuotes: res.localQuotes ?? [],
		};
		void loadQuotes(res.post.id, detail.value.localQuotes, res.post.url);
	} catch (err) {
		error.value = detailError(err);
	}
}, { immediate: true });

// 自分で作ったリノート・引用を、読み込み直さなくても「ポストへの反応」「リノート」に出す。
// 引用やリノート解除の後に、記録を読み直す(引用はサーバーがノートの作成の知らせで記録する)。
async function reloadQuotes(): Promise<void> {
	const d = detail.value;
	if (d == null) return;
	try {
		const res = await api<{ localQuotes?: Detail['localQuotes'] }>('show', { postId: d.post.id });
		d.localQuotes = res.localQuotes ?? [];
		void loadQuotes(d.post.id, d.localQuotes, d.post.url);
	} catch {
		// 読み直せなくても、今の一覧のままにする。
	}
}

function onRenoted(created: { noteId: string; kind: 'renote' | 'quote' }): void {
	const d = detail.value;
	if (d == null || d.localQuotes.some(q => q.noteId === created.noteId)) return;
	d.localQuotes = [{ noteId: created.noteId, userId: '', kind: created.kind, createdAt: new Date().toISOString() }, ...d.localQuotes];
	void loadQuotes(d.post.id, d.localQuotes, d.post.url);
}

function detailError(err: unknown): string {
	if (deniedByRole(err)) return 'あなたのロールでは、Xのポストの詳細を見られません';
	if (err instanceof XMirrorApiError && err.code === 'FETCH_UNAVAILABLE') {
		// 429 で止まっている間や、取得の枠が尽きた間。削除されたポストとは分けて伝える。
		return 'いまはXからの取得を一時的に止めています。しばらくしてから開いてください';
	}
	if (err instanceof XMirrorApiError && err.code === 'NO_SUCH_POST') return 'このポストは見つかりませんでした。削除されたか、非公開になった可能性があります';
	return 'ポストを読み込めませんでした';
}

definePage(() => ({
	// 非表示・削除済みのポストは作者の名前が空で返るので、名前を出さない。
	title: detail.value?.post.author.name ? `${detail.value.post.author.name} のポスト` : 'ポスト',
	icon: 'ti ti-brand-x',
}));
</script>

<style lang="scss" module>
.thread {
	container-type: inline-size;
	overflow: clip;
}

.ancestor {
	border-bottom: solid 0.5px var(--MI_THEME-divider);
	opacity: 0.85;
}

.muted {
	color: var(--MI_THEME-fgTransparentWeak);
	font-size: 0.9em;
}

.link {
	color: var(--MI_THEME-link);
}

.pad {
	padding: 12px 16px;
}

/* 上の段: Elythia と X の切り替え。下の段のタブと見分けがつくよう、塗りの切り替えにする。 */
.sides {
	display: flex;
	gap: 6px;
	padding: 10px 16px 8px;
	border-top: solid 0.5px var(--MI_THEME-divider);
}

.side {
	flex: 1;
	padding: 7px 8px;
	border-radius: 999px;
	font-size: 0.9em;
	white-space: nowrap;
	background: var(--MI_THEME-buttonBg);
}

.sideActive {
	background: var(--MI_THEME-accentedBg);
	color: var(--MI_THEME-accent);
	font-weight: bold;
}

.notice {
	padding: 10px 16px;
	border-bottom: solid 0.5px var(--MI_THEME-divider);
}

.relatedPost {
	border-bottom: solid 0.5px var(--MI_THEME-divider);
}

/* 本体の MkNoteDetailed のタブと同じ見た目にそろえる。 */
.tabs {
	display: flex;
	border-bottom: solid 0.5px var(--MI_THEME-divider);
}

.tab {
	flex: 1;
	padding: 12px 4px;
	border-top: solid 2px transparent;
	border-bottom: solid 2px transparent;
	white-space: nowrap;
	font-size: 0.9em;
}

.tabActive {
	border-bottom: solid 2px var(--MI_THEME-accent);
}

.tabLabel {
	margin-left: 4px;
}

/* 狭い画面やデッキの細いカラムでは文字を詰め、さらに狭ければアイコンと件数だけにする。 */
@container (max-width: 420px) {
	.tab {
		font-size: 0.8em;
	}
}

@container (max-width: 320px) {
	.tabLabel {
		display: none;
	}
}

.tabCount {
	margin-left: 4px;
	opacity: 0.6;
}

.quoteNote {
	border-bottom: solid 0.5px var(--MI_THEME-divider);
}

.reactionTabs {
	display: flex;
	gap: 8px;
	flex-wrap: wrap;
	margin-bottom: 8px;
}

.reactionTab {
	padding: 4px 8px;
	border: solid 1px var(--MI_THEME-divider);
	border-radius: 6px;
}

.reactionTabActive {
	border-color: var(--MI_THEME-accent);
}

.reactionTabCount {
	margin-left: 4px;
}

.userList {
	margin: 0;
	padding: 0;
	list-style: none;
}

.userRow {
	display: flex;
	align-items: center;
	gap: 10px;
	padding: 6px 0;

	& + & {
		border-top: solid 0.5px var(--MI_THEME-divider);
	}
}

.userAvatar {
	flex-shrink: 0;
	width: 36px;
	height: 36px;
}

.userName {
	flex: 1;
	min-width: 0;
	display: flex;
	gap: 6px;
	align-items: baseline;
	overflow: hidden;
	white-space: nowrap;
	color: inherit;
}

.empty {
	padding: 24px;
	text-align: center;
	color: var(--MI_THEME-fgTransparentWeak);
}
</style>
