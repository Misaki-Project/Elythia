/*
 * SPDX-FileCopyrightText: syuilo and misskey-project
 * SPDX-License-Identifier: AGPL-3.0-only
 */

/**
 * Public API for mk-go server plugins (mk-go #2479).
 *
 * サーバープラグインはビルド時に取り込まれる。運営者が `plugins/` に置いた
 * ものを mk-go が Go と TypeScript の両方まとめてビルドに含める。
 *
 * # 内部コンポーネントを直接使わないこと
 *
 * プラグインは**このモジュールだけ**を import する。`MkNote` のような内部
 * コンポーネントを直接使うと、upstream Misskey のリファクタで壊れる。
 * ここに無いものが必要になったら、mk-go 側に追加を要求すること
 * (公開面を広げるのは意図的な判断として扱う)。
 *
 * # AiScript プラグインとの違い
 *
 * AiScript 版 (`plugin.ts`) は**利用者が自分で入れる**もので、サンドボックス
 * された環境で動く。こちらは**運営者がビルドに含める**もので、サンドボックスは
 * 無く、利用者のセッションで任意の JS として動く。信頼できる作者のものだけを
 * 組み込むこと。
 */

import { computed, defineAsyncComponent, provide, shallowRef } from 'vue';
import type { ComputedRef } from 'vue';
import type { Component } from 'vue';
import type { entities } from 'misskey-js';
import { FILE_TYPE_BROWSERSAFE } from '@@/js/const.js';
import type { Content } from '@/components/MkLightbox.item.vue';
import { misskeyApi } from '@/utility/misskey-api.js';
import { $i } from '@/i.js';
import { instance } from '@/instance.js';
import { DI } from '@/di.js';
import { prefer } from '@/preferences.js';
import { store } from '@/store.js';
import { useStream } from '@/stream.js';
import { miLocalStorage } from '@/local-storage.js';
import type { MenuItem } from '@/types/menu.js';
import type { ReactionTarget } from '@/utility/reaction-target.js';

/*
 * Misskey のコンポーネントを再公開する。
 *
 * プラグインは同じバンドルに入るので技術的には何でも import できるが、
 * **ここに出ているものだけが「壊さないと約束する範囲」**。これ以外を使うと、
 * 上流のリファクタで黙って壊れる。
 *
 * 追加してほしいものがあれば mk-go 側に要求すること (公開面を広げるのは
 * 意図的な判断として扱う)。
 */
export { default as MkInput } from '@/components/MkInput.vue';
export { default as MkButton } from '@/components/MkButton.vue';
export { default as MkFolder } from '@/components/MkFolder.vue';
export { default as MkLoading } from '@/components/global/MkLoading.vue';
export { default as MkSelect } from '@/components/MkSelect.vue';
export { default as MkRadios } from '@/components/MkRadios.vue';
export { default as MkSwitch } from '@/components/MkSwitch.vue';
export { default as MkAvatar } from '@/components/global/MkAvatar.vue';
export { default as MkUserName } from '@/components/global/MkUserName.vue';
export { default as MkTime } from '@/components/global/MkTime.vue';
// 空や見つからないときの表示 (本体の一覧と同じ絵と文言の形。#94)。
export { default as MkResult } from '@/components/global/MkResult.vue';
// 読み込みに失敗したときの表示と再読み込みのボタン (本体の一覧と同じもの。#102)。
export { default as MkError } from '@/components/global/MkError.vue';
// ルーターやダイアログをAPIモジュールの読み込みだけで初期化しない。
export const MkA = defineAsyncComponent(() => import('@/components/global/MkA.vue'));
export const MkUrl = defineAsyncComponent(() => import('@/components/global/MkUrl.vue'));
export const MkSensitiveMediaGuard = defineAsyncComponent(() => import('@/components/MkSensitiveMediaGuard.vue'));
/**
 * Renders a note exactly as timelines do. 受け取るのは notes/show などの応答そのもの。
 * プラグインがノートを本体と同じ見た目で並べるために公開する (x-mirror の反応集)。
 */
export const MkNote = defineAsyncComponent(() => import('@/components/MkNote.vue'));
export { default as PageWithHeader } from '@/components/global/PageWithHeader.vue';
/**
 * サーバープラグインの秘密の値 (API キーなど) の入力欄 (Elythia #3470)。
 * `plugin` にプラグイン名を渡すと、`Definition.Secrets` で宣言した値の入力欄を出す。
 * 値は書き込み専用で、保存後は「設定済み」と末尾 4 文字しか出ない。保存・削除は
 * 管理者だけができる。コントロールパネルのサーバープラグイン一覧にも同じものが出る
 * ので、独自の管理画面に置くのは任意。
 *
 * 遅延読み込みにする。この部品はダイアログ (`@/os.js`) を使うので、そのまま
 * import すると plugin-api を読むだけでルーターまで巻き込む。
 */
export const MkPluginSecrets = defineAsyncComponent(() => import('@/components/MkPluginSecrets.vue'));
/**
 * Hides sensitive or data-saver media until revealed, following the user's settings (Elythia #4191).
 *
 * 本体のメディア表示と同じ規則 (`nsfw` の設定、データセーバー、表示前の確認、強調の枠) で隠す。
 * props は `isSensitive` (必須)、`type` (`'image' | 'video' | 'audio'`、既定は `'image'`)、
 * `size` (バイト数。データセーバーが有効なときの表示に使う)、`controls` (表示した後に隠し直すボタン。既定は true)。
 *
 * **隠している間は既定の slot を描画しない。** 表示を押してから slot を描画するので、
 * 中身の画像や動画は表示されるまで取得されない。slot には隠し直す関数 `hide` を渡す。
 * 根の要素は親の幅と高さに従うので、隠している間の大きさは親で決める (縦横比を保つなら親に `aspect-ratio` を付ける)。
 * `isSensitive` か利用者の設定 (`nsfw` / データセーバー) が変わると、表示した後でも既定の状態に戻す。
 *
 * 遅延読み込みにする。判定がダイアログ (`@/os.js`) を使うため。
 */
export const MkSensitiveMedia = defineAsyncComponent(() => import('@/components/MkSensitiveMedia.vue'));
export { useMkSelect } from '@/composables/use-mkselect.js';
/**
 * The "new notes" pill at the top of the host timelines (#168).
 *
 * 読んでいる位置を動かさずに新着を知らせる。一覧の頭に、読み足す分があるときだけ置く。
 * emits: click (足して先頭へ戻る)
 */
export { default as MkTimelineNewNotes } from '@/components/MkTimelineNewNotes.vue';
/** Whether the reader is at the top of a list, and whether the screen is in sight (#168). */
export { useTimelineScroll } from '@/composables/use-timeline-scroll.js';

/**
 * The reactions row of a note (#92).
 *
 * ノートではないもの (x-mirror の X のポストなど) に使うときは、同じ部品の中で
 * `provideReactionTarget` を呼び、送り先を差し替える。`noteId` には対象の ID を渡す。
 */
export const MkReactionsViewer = defineAsyncComponent(() => import('@/components/MkReactionsViewer.vue'));

/** Draws one reaction, a Unicode emoji or a custom emoji (`:name@.:`), like the tabs of a note's details. */
export const MkReactionIcon = defineAsyncComponent(() => import('@/components/MkReactionIcon.vue'));

export type { MenuItem, ReactionTarget };

/**
 * Pull-to-refresh of the host timelines (#94).
 *
 * `refresher` に読み直す関数を渡す。本体のタイムラインと同じく、利用者の設定
 * (`timelinePreferences().pullToRefresh`) が無効なら使わない。
 */
export const MkPullToRefresh = defineAsyncComponent(() => import('@/components/MkPullToRefresh.vue'));
/**
 * The box the host's notes show a translation in (翻訳中の表示と、「〇〇から翻訳」と訳文)。
 * props: { translating: boolean; translation: { sourceLang: string; text: string } | null }
 */
export const MkTranslation = defineAsyncComponent(() => import('@/components/MkTranslation.vue'));
/**
 * A time series chart drawn like the host's admin charts (#138)。本体の管理画面の
 * グラフと同じ Chart.js の設定 (テーマ、ツールチップ、縦線、凡例) で描く。
 * props: { times; series: PluginChartSeries[]; unit: 'minute' | 'hour' | 'day';
 * type?: 'bar' | 'line'; stacked?; yMax?; ySuffix?; legend?; height? }
 * 凡例やツールチップに出る系列の名前は、プラグインが訳した文字列を渡す。
 */
export const MkPluginChart = defineAsyncComponent(() => import('@/components/MkPluginChart.vue'));
export type { PluginChartSeries, PluginChartType, PluginChartUnit } from '@/utility/plugin-chart.js';
/**
 * The day-grouped timeline of the host's moderation log (#141)。
 * props: { events: { id: string; timestamp: number; data: T }[]; groupBy?: 'd' | 'h' }
 * スロット left / right に { event, timestamp, delta } を渡す。新しい順に並べ、日 (か時) の
 * 境目に見出しを入れる。プラグインのモデレーションの履歴を、本体のログと同じ形で出すのに使う。
 */
export const MkTl = defineAsyncComponent(() => import('@/components/MkTl.vue'));

/**
 * Whether the viewer may use the server's translator: 本体のノートのメニューの
 * 「翻訳」と同じく、ロールの canUseTranslator と、サーバーに翻訳の設定があること。
 * 実際に訳すのはプラグインのバックエンド (plugin.TranslatorContext) で、そちらでも
 * ロールを確かめる。
 */
export function translatorAvailable(): boolean {
	return $i?.policies.canUseTranslator === true && instance.translatorAvailable;
}

/** The language to translate into: 本体のノートの翻訳と同じく、表示の言語の設定か、ブラウザの言語。 */
export function translationTargetLang(): string {
	return miLocalStorage.getItem('lang') ?? navigator.language;
}

/**
 * The user's settings the host timelines follow (#94).
 *
 * pullToRefresh: 上から引っ張って読み直すか。infiniteScroll: 下までスクロールしたら
 * 続きを自動で読むか (本体は「もっと見る」のボタンに `v-appear` を付けて読む)。
 */
export function timelinePreferences(): { pullToRefresh: ComputedRef<boolean>; infiniteScroll: ComputedRef<boolean> } {
	return {
		pullToRefresh: computed(() => prefer.s.enablePullToRefresh),
		infiniteScroll: computed(() => prefer.s.enableInfiniteScroll),
	};
}

/**
 * Sends the reactions of `MkReactionsViewer` inside this component to `target` (#92).
 *
 * `<script setup>` の中で呼ぶ (`provide` なので)。
 */
export function provideReactionTarget(target: ReactionTarget): void {
	provide(DI.reactionTarget, target);
}

/**
 * Opens the host's popup menu (`os.popupMenu`) (#92).
 *
 * 本体のメニューと同じく、開いている間は他のメニューを開けない。
 */
export async function popupMenu(items: (MenuItem | null)[], anchorElement?: HTMLElement | EventTarget | null): Promise<void> {
	const os = await import('@/os.js');
	await os.popupMenu(items, anchorElement);
}

/**
 * Decides the visibility and localOnly of a renote the way the host's renote
 * menu does (#93).
 *
 * 利用者の設定 (公開範囲を記憶するか、既定の公開範囲と連合なし) と、元の公開範囲の
 * 狭い方を使う。プラグインが本体のノートでないものをリノートするときに使う。
 */
export async function renoteVisibility(source: 'public' | 'home' | 'followers' = 'public'): Promise<{ visibility: 'public' | 'home' | 'followers' | 'specified'; localOnly: boolean }> {
	const [{ prefer }, { store }, { smallerVisibility }] = await Promise.all([
		import('@/preferences.js'), import('@/store.js'), import('@/utility/get-note-menu.js'),
	]);
	const configured = prefer.s.rememberNoteVisibility ? store.s.visibility : prefer.s.defaultNoteVisibility;
	const localOnly = prefer.s.rememberNoteVisibility ? store.s.localOnly : prefer.s.defaultNoteLocalOnly;
	return { visibility: smallerVisibility(source, configured), localOnly };
}

/** Shows the host's toast (`os.toast`) (#93). */
export async function toast(message: string): Promise<void> {
	const os = await import('@/os.js');
	os.toast(message);
}

/** Shows the host's alert dialog (`os.alert`) (#93). */
export async function alert(props: { type?: 'error' | 'info' | 'success' | 'warning'; title?: string; text?: string }): Promise<void> {
	const os = await import('@/os.js');
	await os.alert(props);
}

export { isYouTubeVideoId } from '@/utility/youtube-embed.js';

/**
 * Plays a YouTube video in front of the page (#89). 外を押すか Esc で閉じ、
 * 閉じたらプレイヤーごと外すので再生も止まる。ID でなければ何もせず false。
 */
export async function openYouTubePlayer(videoId: string, title?: string): Promise<boolean> {
	const { isYouTubeVideoId } = await import('@/utility/youtube-embed.js');
	if (!isYouTubeVideoId(videoId)) return false;
	const [os, { default: MkYouTubeModal }] = await Promise.all([import('@/os.js'), import('@/components/MkYouTubeModal.vue')]);
	const { dispose } = os.popup(MkYouTubeModal, { videoId, title }, { closed: () => dispose() });
	return true;
}

/** Asks with the host's confirm dialog (`os.confirm`). Resolves true when accepted (#94). */
export async function confirm(props: { type?: 'error' | 'info' | 'success' | 'warning' | 'question'; title?: string; text?: string; okText?: string; cancelText?: string }): Promise<boolean> {
	const os = await import('@/os.js');
	const { canceled } = await os.confirm({ type: props.type ?? 'question', title: props.title, text: props.text, okText: props.okText, cancelText: props.cancelText });
	return !canceled;
}

/** A field of {@link form}: 本体のフォームのダイアログの項目のうち、文字と切り替えだけ。 */
export type PluginFormField =
	| { type: 'string'; label: string; description?: string; default?: string; required?: boolean; multiline?: boolean }
	| { type: 'boolean'; label: string; description?: string; default?: boolean };

/** The answers of {@link form}, keyed like the fields. */
export type PluginFormResult<F extends Record<string, PluginFormField>> = {
	[K in keyof F]: F[K] extends { type: 'boolean' } ? boolean : string;
};

/**
 * Asks with the host's form dialog (`os.form`) (#94). やめたら null。
 * 入力欄をプラグインの画面の中に出さずに、本体のダイアログで聞くために使う。
 */
export async function form<F extends Record<string, PluginFormField>>(title: string, fields: F): Promise<PluginFormResult<F> | null> {
	const os = await import('@/os.js');
	const res = await os.form(title, fields);
	if (res.canceled === true) return null;
	const out: Record<string, string | boolean> = {};
	for (const [key, field] of Object.entries(fields)) {
		const v = (res.result as Record<string, unknown>)[key];
		out[key] = field.type === 'boolean' ? v === true : typeof v === 'string' ? v : '';
	}
	return out as PluginFormResult<F>;
}

/**
 * Opens the host's post form (`os.post`) with the text filled in (#93).
 *
 * フォームを閉じると、そのあいだに投稿したノートを返す (投稿しなければ空)。
 * 投稿したノートは `NoteEvents` でもサーバー側のプラグインに届くが、そちらは
 * 応答の後に別に動くので、画面はこの戻り値で先に反映する。
 */
export async function openPostForm(props: { initialText?: string; initialCaret?: 'start' | 'end' }): Promise<PostedNote[]> {
	const [os, { globalEvents }] = await Promise.all([import('@/os.js'), import('@/events.js')]);
	// 投稿フォームは投稿のたびに notePosted を出す。開いているあいだだけ聞く (#93)。
	const posted: PostedNote[] = [];
	const onPosted = (note: entities.Note): void => {
		posted.push({ id: note.id, text: note.text, visibility: note.visibility, localOnly: note.localOnly === true });
	};
	globalEvents.on('notePosted', onPosted);
	try {
		// 下書きは読みも書きもしない (instant)。本体の下書きの鍵は「ふつうのノート」で
		// 1つなので、読むと前に開いたフォームの本文が initialText に勝ち、書くと
		// ふだんの書きかけを上書きする。
		await os.post({ initialText: props.initialText, initialCaret: props.initialCaret, instant: true });
	} finally {
		globalEvents.off('notePosted', onPosted);
	}
	return posted;
}

/** A note posted from {@link openPostForm}. misskey-js の Note をそのまま渡さない。 */
export type PostedNote = {
	id: string;
	text: string | null;
	visibility: 'public' | 'home' | 'followers' | 'specified';
	localOnly: boolean;
};

/**
 * Asks before reacting when the user wants it (`confirmOnReact`), the way the
 * host's notes do (#92). 確かめない設定なら、すぐ true を返す。
 */
export async function confirmReaction(reaction: string): Promise<boolean> {
	const [{ prefer }, os, { i18n }] = await Promise.all([import('@/preferences.js'), import('@/os.js'), import('@/i18n.js')]);
	if (!prefer.s.confirmOnReact) return true;
	const result = await os.confirm({ type: 'question', text: i18n.tsx.reactAreYouSure({ emoji: reaction.replace('@.', '') }) });
	return !result.canceled;
}

/**
 * Opens the host's reaction picker (#92).
 *
 * 本体のノートと同じピッカーで、利用者の絵文字パレットとカスタム絵文字が使える。
 * 選ばれた文字列 (Unicode 絵文字か `:name:`) を onChosen に渡す。
 */
export async function showReactionPicker(anchorElement: HTMLElement | null, onChosen: (reaction: string) => void, onClosed?: () => void): Promise<void> {
	const { reactionPicker } = await import('@/utility/reaction-picker.js');
	reactionPicker.show(anchorElement, null, onChosen, onClosed);
}
export { definePage } from '@/page.js';

/**
 * 標準ユーザー表示コンポーネントへ渡す公開ユーザー情報。
 *
 * **SlotUser と違い、misskey-js の型をそのまま公開している。** MkAvatar /
 * MkUserName の props へそのまま渡せることを優先した。そのぶん upstream が
 * UserLite を変えると、ここで約束する形も一緒に変わる。
 */
export type PluginUser = entities.UserLite;

/** Content that can be offered to a plugin preview provider. */
export type PreviewInput =
	| { kind: 'url'; href: string }
	| {
		kind: 'file';
		file: {
			id: string;
			name: string;
			size: number;
			url: string;
			declaredMimeType: string | null;
			detectedMimeType: string | null;
		};
	};

/** Runtime state available to a preview provider after it has matched. */
export type PreviewContext = {
	detail: boolean;
	/** True only after the user explicitly requested a manual preview. */
	manual?: boolean;
	/** The current value of the provider's named preference, if any. */
	preferenceValue?: unknown;
	revealed: boolean;
	active: boolean;
	inViewport: boolean;
	source: { kind: 'note'; noteId: string } | null;
};

export type PreviewPresentation = 'automatic' | 'manual' | 'disabled';

/** A lazy preview implementation registered by a bundled server plugin. */
export type PreviewProvider<T = unknown> = {
	id: string;
	priority?: number;
	requiresDetail?: boolean;
	/** Reads an existing native preference and exposes its value to presentation/load. */
	preferenceKey?: string;
	/** Chooses automatic loading, a manual action, or no preview for this context. */
	presentation?: (input: PreviewInput, context: PreviewContext) => PreviewPresentation;
	/** Text for the manual preview action. */
	manualLabel?: string;
	loadingComponent?: Component;
	match(input: PreviewInput): boolean;
	load(input: PreviewInput, context: PreviewContext, signal: AbortSignal): Promise<T>;
	component: Component;
};

/** A provider after its plugin namespace has been applied. */
export type PreviewRegistration = {
	id: string;
	plugin: string;
	provider: PreviewProvider;
};

/** A synchronous plain-text transform for text pasted into the post form. */
export type PasteTextTransform = (text: string) => string;

type PasteTextRegistration = {
	id: string;
	plugin: string;
	transform: PasteTextTransform;
	options?: PasteTextTransformOptions;
};

/** Optional native preference and notification resolved by the post form at paste time. */
export type PasteTextTransformOptions = {
	enabledPreferenceKey?: string;
	/** Resolves localized feedback at paste time, after this transform changes the text. */
	notification?: () => string;
};

export type PasteTextTransformRuntime = {
	isPreferenceEnabled: (key: string) => boolean | undefined;
};

export type TransformedPasteText = { text: string; notification?: string };

/**
 * A per-note value the author sets from a post form button (#4199).
 *
 * 値は `notes/create` の `pluginOptions.<プラグイン名>` としてそのまま送られ、
 * バックエンドの `plugin.NoteDeliveryRegistration.Prepare` が受け取る。本体は
 * 中身を読まない。
 */
export type NoteOptionDefinition = {
	/** Icon class of the footer button (例: 'ti ti-world-share')。 */
	icon: string;
	/** Tooltip and dialog title, resolved each time so it follows the language setting. */
	label: () => string;
	/**
	 * Edits the value inside a host dialog. Receives `modelValue` and emits
	 * `update:modelValue`. 未設定のときの `modelValue` は null。
	 */
	component: SlotComponent;
	/**
	 * Whether a value asks for anything. 偽なら送らず、ボタンも強調しない。
	 * 省略すると null / undefined 以外を設定済みとみなす。
	 */
	isSet?: (value: unknown) => boolean;
	/**
	 * One line the post form shows while the value is set (#4405). 例:
	 * 「指定したサーバーにだけ配送: 2サーバー・16人のフォロワー」。押すとダイアログを開き、
	 * 横の外すボタンで値を消す。ダイアログの中でも、クリアの横に出す。省略するか null を返すと、行を出さない。
	 */
	summary?: (value: unknown, context: NoteOptionContext) => string | null;
	/**
	 * Text shown next to the dialog's clear button while editing (#4405). 2行まで
	 * (`\n` で改行する。超えた分は切る)。未設定の値 (null) でも呼ぶので、
	 * 「何も絞らない」ことの説明にも使える。省略すると summary を使う。
	 */
	footer?: (value: unknown, context: NoteOptionContext) => string | null;
	/**
	 * One line the post form shows while no value is set, for a reply or a quote
	 * (#160). 例: 「返信先の配送制限を引き継ぎます」。返信先・引用元が無い
	 * フォームでは呼ばない。値を設定すると、代わりに summary を出す。この行には
	 * 外すボタンを付けない (外す値が無いため)。押すとダイアログを開く。
	 */
	contextSummary?: (context: NoteOptionContext) => string | null;
};

/**
 * The notes the post form refers to (#160). ノートを作るとき、本体は返信先と
 * 引用元を `plugin.NoteDeliveryRegistration.Inherit` に渡すので、プラグインは
 * それを前提に説明を出せる。IDだけを渡す (URLを貼った引用では、ノートの中身を
 * 読んでいない)。
 */
export type NoteOptionContext = {
	/** The note the form replies to, or null. */
	replyId: string | null;
	/** The note the form quotes, or null. 本文を書かずに投稿するとリノートになるが、区別しない。 */
	quoteId: string | null;
};

const noContext: NoteOptionContext = { replyId: null, quoteId: null };

/** A registered post form option. `plugin` is also its key in `pluginOptions`. */
export type NoteOptionRegistration = NoteOptionDefinition & { plugin: string };

/**
 * What a note header badge receives about the note (#4405).
 *
 * **misskey-js の Note をそのまま渡さない。** 上流が Note の形を変えても、
 * プラグインとの約束がここで止まるようにする。必要な項目が増えたら足す。
 */
export type BadgeNote = {
	id: string;
	userId: string;
	/** The author's host. ローカルのノートでは null。 */
	userHost: string | null;
	visibility: 'public' | 'home' | 'followers' | 'specified';
	localOnly: boolean;
};

/**
 * A badge drawn next to the visibility and local-only icons of a note header
 * (#4405). `component` は `note` ([BadgeNote]) を唯一の prop として受け取る。
 * 何も出さないときは空の要素を描けばよい。
 */
export type NoteHeaderBadgeDefinition = {
	component: SlotComponent;
};

/** A registered note header badge. */
export type NoteHeaderBadgeRegistration = NoteHeaderBadgeDefinition & { plugin: string };

/**
 * Media owned by a plugin, rather than a drive file: a fetched Blob, or for
 * video and audio the URL of the plugin's own route (#153)。
 *
 * URL は、プラグインのバックエンドが `plugin.MediaURL` で出した再生用の URL
 * (`/api/plugin/<自分の名前>/...?_mu=...`) だけを受ける。ブラウザが Range で
 * 必要な部分を順に取りに行くので、長い動画を一括で読まずに再生でき、どこへでも
 * シークできる。どこまで先読みするかはブラウザが決める。
 */
export type PluginMediaItem = PluginMediaItemBase & ({ blob: Blob; url?: never } | { url: string; blob?: never });

type PluginMediaItemBase = {
	id: string;
	type: 'image' | 'video' | 'audio';
	width?: number | null;
	height?: number | null;
	filename?: string | null;
	alt?: string;
	isSensitive?: boolean;
	initiallyRevealed?: boolean;
};

/**
 * 重複を除き、users/show の上限（100人）ごとに公開ユーザー情報を取得する。
 *
 * 存在しない・凍結中などで見えないユーザーは結果から黙って消えるので、結果の件数は
 * 入力以下になる (順序も入力と一致するとは限らない)。形式が不正な ID が混ざると、
 * その 100 件のまとまりごと失敗してエラーを返す。
 */
export async function getUsers(userIds: string[]): Promise<PluginUser[]> {
	const ids = [...new Set(userIds)];
	const users: PluginUser[] = [];
	for (let start = 0; start < ids.length; start += 100) {
		users.push(...await misskeyApi('users/show', { userIds: ids.slice(start, start + 100) }));
	}
	return users;
}

/**
 * Named locations a plugin can render into.
 *
 * **コンポーネント名ではなく「意味的な位置」で定義する。** upstream が
 * `MkUserInfo` を別名にしても、位置の意味は変わらないのでプラグインは壊れない。
 */
export type SlotName =
	/** ユーザーのプロフィール。表示中のユーザーが ctx.user に入る。 */
	| 'profile:info'
	/** 設定 > プロフィール。自分の設定を編集させたいときはここ。 */
	| 'settings:profile'
	/**
	 * コントロールパネル > 連合。一覧の手前に出る。
	 *
	 * **描画されることは権限の保証ではない。** ここに出るのはページが
	 * モデレーター向けだからでしかないので、プラグインは API 側で
	 * `Request.IsModerator()` を必ず見ること。
	 */
	| 'admin:federation'
	/**
	 * インスタンス情報の概要タブ。対象のホストが ctx.host に入る。
	 *
	 * `admin:federation` と同じく、**描画されることは権限の保証ではない**。
	 */
	| 'admin:instance-info'
	/**
	 * ユーザーのモデレーション画面 (コントロールパネル > ユーザー) の概要タブ。
	 * 対象のユーザーが ctx.user に入る。
	 *
	 * `profile:info` と位置は似ているが**見せる相手が違う**。あちらは公開
	 * プロフィールなので、モデレーターにだけ見せたいものをそちらへ出すと
	 * 全員に見える。裁く材料はこちらへ置くこと。
	 *
	 * `admin:federation` と同じく、**描画されることは権限の保証ではない**。
	 */
	| 'admin:user'
	/**
	 * 通報の一覧 (コントロールパネル > 通報) の各カード。対象の通報が
	 * ctx.report に入る (#3183)。
	 *
	 * 一覧のカードは畳まれているので、**モデレーターがカードを開いたときに
	 * 初めて描画される**。閉じて開き直したときに、もう一度描画されることもある
	 * (スマートフォンのフォルダのページ表示)。
	 *
	 * 通報ごとの補足 (要約・過去の対応・外部の判定など) は、モデレーターが
	 * 判断するその場所に出す。**枠は表示専用**で、解決などの操作は本体の
	 * ボタンが行う。
	 *
	 * `admin:federation` と同じく、**描画されることは権限の保証ではない**。
	 */
	| 'admin:abuse-report';

/** Minimal user shape handed to slots. 内部の型をそのまま渡さない。 */
export type SlotUser = {
	id: string;
	username: string;
	host: string | null;
};

/**
 * Minimal abuse report shape handed to the `admin:abuse-report` slot (#3183).
 *
 * 本文 (comment) やモデレーションノートは渡さない。要るならプラグインが API
 * (`admin/abuse-user-reports`) で読む。内部の型をそのまま渡すと、本家が
 * 応答の形を変えたときにプラグインが壊れる。
 */
export type SlotAbuseReport = {
	id: string;
	targetUserId: string;
	reporterId: string;
	/** Whether a moderator has resolved the report. */
	resolved: boolean;
	/** How it was resolved; null while unresolved or when left unset. */
	resolvedAs: 'accept' | 'reject' | null;
};

export type SlotContext = {
	/** プロフィール系のスロットで、表示中のユーザー。 */
	user?: SlotUser;
	/** インスタンス系のスロットで、表示中のホスト。 */
	host?: string;
	/** `admin:abuse-report` で、表示中の通報。 */
	report?: SlotAbuseReport;
};

/**
 * Mounts a plugin's UI into `el`.
 *
 * **素の DOM 要素を渡す。** Vue のインスタンスを共有しないので、upstream の
 * Vue 更新でプラグインが壊れない。プラグイン側は Vue でも素の DOM でも好きに
 * 書ける。
 *
 * 戻り値に関数を返すと、スロットが破棄されるときに呼ばれる (後片付け用)。
 */
export type SlotMount = (el: HTMLElement, ctx: SlotContext) => void | (() => void);

/**
 * A Vue component rendered inside a slot, receiving `ctx` as its only prop.
 *
 * **Misskey のコンポーネントを使うならこちら。** ホストの Vue インスタンスと
 * アプリの provide/inject をそのまま引き継ぐので、`MkInput` などが本体と同じ
 * 見た目・挙動で動く。
 *
 * 代償として、上流が該当コンポーネントの props を変えるとプラグインが壊れる。
 * 見た目の完全一致と引き換えの追従コストとして受け入れる (mk-go #2484)。
 */
export type SlotComponent = Component;

/** A slot registration accepts either form. */
export type SlotRenderer = SlotMount | { component: SlotComponent };

/** A page a plugin adds to the router. */
export type PluginPage = {
	/**
	 * Path under the plugin's namespace. `/foo` は `/plugin/<name>/foo` になる。
	 *
	 * **名前空間を切るのは意図的。** 本体のパスと混ざると、upstream が同名の
	 * ページを足したときに衝突する。
	 */
	path: string;

	/** The component rendered for this page. */
	component: SlotComponent;

	/** ナビゲーションに項目を出すときのラベル。省くと出さない。 */
	navTitle?: string;

	/** ナビ項目のアイコン (例: 'ti ti-device-gamepad')。 */
	navIcon?: string;

	/** 「見つける」の追加タブにも表示する。componentはembedded propへ対応する。 */
	explore?: boolean;

	/**
	 * ログインしていないと開けないページにする。本体のページと同じく、開くと
	 * ログインを求める表示に替わり、ナビの項目もログイン中だけ出す。
	 *
	 * **見せないのは UI の都合でしかない。** バックエンドは `Request.UserID()`
	 * が空のときに必ず自分で断ること。
	 */
	loginRequired?: boolean;

	/**
	 * 管理画面として `/admin/plugin/<name>` の下に置く。
	 *
	 * 表示はモデレーター以上に限られるが、**それは UI の都合でしかない**。
	 * バックエンドは `Request.IsModerator()` で必ず自分で守ること。
	 */
	admin?: boolean;
};

/** A per-column choice a plugin timeline offers in the deck (#75). */
export type PluginTimelineOption = { value: string; label: string };

export type PluginTimelineSetting = {
	key: string;
	label: string;
	options: PluginTimelineOption[];
	/**
	 * Options that depend on the user (購読中のアカウントの一覧など)。メニューを開く
	 * たびに読み、options の後ろに並べる。これを持つ設定は、ここから選んだ値を
	 * 保存したまま渡す (今もその値があるかは、プラグインの側で確かめる)。
	 */
	moreOptions?: () => Promise<PluginTimelineOption[]>;
	/** 省くと options の先頭。 */
	default?: string;
};

/**
 * A timeline a plugin adds next to home / local / social / global (#75).
 *
 * タイムラインのタブと、デッキの専用のカラムの両方に出る。中身は component が
 * 描き、`settings` (デッキではカラムごとの値、タブでは既定値) と `inDeck` を
 * props で受け取る。
 */
export type PluginTimeline = {
	/** プラグインの中で一意なキー。英小文字・数字・`-` だけ。 */
	key: string;
	title: string;
	icon: string;
	component: SlotComponent;
	/** 表示してよいか。省くとログイン中だけ表示する。 */
	available?: (me: SlotUser | null) => boolean;
	settings?: PluginTimelineSetting[];
	/**
	 * Whether the timeline page shows the fixed post form above it (#94).
	 * 省くと本体の設定 (「タイムライン上部に投稿フォームを表示する」) に従う。false なら
	 * 投稿フォームも、その切り替えも出さない (ノートを書く場所ではないタイムライン向け)。
	 */
	postForm?: false;
};

export type PluginTimelineProps = {
	settings: Record<string, string>;
	inDeck: boolean;
};

/**
 * Events a plugin timeline component may emit. `title` は、デッキのカラムの見出しを
 * 中身に合わせて変える (選んだアカウントの名前など)。null で元の見出しに戻す。
 * カラムに名前を付けてあれば、そちらが優先される。タブでは使わない。
 */
export type PluginTimelineEmits = {
	(ev: 'title', title: string | null): void;
};

export type PluginHost = {
	/** プラグイン名 (mk-go 側の Definition.Name と同じ)。 */
	readonly name: string;

	/** ログイン中のユーザー。未ログインなら null。 */
	readonly me: SlotUser | null;

	/**
	 * Renders into a named slot.
	 *
	 * 同じスロットに複数のプラグインが登録できる。描画順は
	 * プラグイン名の昇順で固定する。
	 */
	slot(name: SlotName, renderer: SlotRenderer): void;

	/** Registers a lazy content preview under this plugin's namespace. */
	readonly preview: {
		register<T = unknown>(provider: PreviewProvider<T>): void;
	};

	/** Synchronous plain-text transforms for text pasted into the post form. */
	readonly postForm: {
		registerPasteTransform(id: string, transform: PasteTextTransform, options?: PasteTextTransformOptions): void;
		/**
		 * Adds a footer button that sets this plugin's per-note value (#4199).
		 * 1 つのプラグインにつき 1 つまで (`pluginOptions` のキーがプラグイン名のため)。
		 */
		registerNoteOption(option: NoteOptionDefinition): void;
	};

	/** Additions to how notes are drawn. */
	readonly note: {
		/**
		 * Draws a badge in the note header, next to the local-only icon (#4405).
		 * 1 つのプラグインにつき 1 つまで。並びはプラグイン名の昇順。
		 */
		registerHeaderBadge(badge: NoteHeaderBadgeDefinition): void;
	};

	/** Events this plugin's backend sends with `plugin.PublishClientEvent` (#167). */
	readonly events: {
		/**
		 * Listens to one type of event, and returns the function that stops it.
		 *
		 * `available` が false のときと、プラグインが無効のときは、何も届かない。つながっていないあいだの知らせは後から届かないので、画面は
		 * 開いたときに自分で読む。中身 (body) は「何かが変わった」ことの手掛かりで、
		 * 見せるものは API で取り直す。画面を閉じるときは、必ず返した関数を呼ぶ。
		 */
		on(type: string, listener: (body: unknown) => void): () => void;
		/**
		 * Whether events are delivered. 未ログインのときと、利用者がリアルタイム
		 * モードを切っているときは false (本体のタイムラインと同じく、接続を張らない)。
		 * そのときは、画面が見えているあいだにときどき読み直すとよい。
		 */
		readonly available: boolean;
	};

	/**
	 * Calls an mk-go API endpoint.
	 *
	 * 自分のバックエンド側は `plugin/<name>/<path>` で呼べる。
	 * 認証は利用者のセッションがそのまま使われる。
	 */
	api<T = unknown>(endpoint: string, params?: Record<string, unknown>, options?: { signal?: AbortSignal }): Promise<T>;

	/** Fetches a Response from this plugin's root-relative API path using the host session. */
	fetch(path: string, options?: RequestInit): Promise<Response>;

	/**
	 * Opens browser-safe fetched Blobs, or media URLs of this plugin's own
	 * routes (video and audio only), in the host media viewer.
	 */
	openMedia(items: PluginMediaItem[], initialId?: string): Promise<void>;

	/**
	 * Reports whether media should start hidden under the user's settings.
	 *
	 * `MkSensitiveMedia` と同じ判定 (`nsfw` の設定とデータセーバー)。部品で足りないときに使う。
	 */
	shouldHideSensitiveMedia(isSensitive: boolean): boolean;

	/**
	 * Asks for confirmation before revealing sensitive media when the user wants it.
	 *
	 * 利用者が確認を求める設定でなければ、すぐ true を返す。取り消されたら false。
	 */
	canRevealSensitiveMedia(isSensitive: boolean): Promise<boolean>;
};

export type PluginDefinition = {
	name: string;

	/**
	 * Pages this plugin adds to the router.
	 *
	 * **`setup` ではなくここで宣言する。** ルーターはモジュール読み込み時に
	 * 現在の URL を解決するので、`setup` で登録すると**直接アクセスが 404 に
	 * なる** (画面遷移では動くので気付きにくい)。宣言なら読み込み順に依存
	 * しない。
	 */
	pages?: PluginPage[];

	/**
	 * Timelines this plugin adds to the timeline tabs and deck columns (#75).
	 *
	 * pages と同じく宣言で渡す。保存されたタブやカラムを起動時に復元するので、
	 * setup を待たずに解決できる必要がある。
	 */
	timelines?: PluginTimeline[];

	/**
	 * Display names of the actions this plugin records in the moderation log.
	 *
	 * サーバー側の `plugin.LogModeration` に渡した Action をキーにする。管理画面の
	 * モデレーションログが、種類 `pluginAction` の行の見出しに使う。無い Action は
	 * 名前をそのまま出す。
	 */
	moderationLogActions?: Record<string, string>;

	setup: (host: PluginHost) => void | Promise<void>;
};

/**
 * Declares a plugin. プラグインはこれを default export する。
 */
export function definePlugin(def: PluginDefinition): PluginDefinition {
	return def;
}

export type Registration = { plugin: string; renderer: SlotRenderer };

/** A declared page, with its resolved absolute path. */
export type PageRegistration = PluginPage & { plugin: string; fullPath: string };

const registry = new Map<SlotName, Registration[]>();
const previewRegistry = new Map<string, PreviewRegistration>();
const pasteTransformRegistry = new Map<string, PasteTextRegistration>();
const noteOptionRegistry = new Map<string, NoteOptionRegistration>();
// バッジはノートの描画より後に登録されうる (プラグインの setup は非同期で、
// バックエンドに問い合わせてから登録するものがある)。描画済みのノートにも出す
// ため、反応する値に持つ。
const noteHeaderBadgeRegistry = shallowRef<NoteHeaderBadgeRegistration[]>([]);

function registerNoteHeaderBadge(plugin: string, badge: NoteHeaderBadgeDefinition): void {
	if (badge == null || badge.component == null) {
		throw new Error(`Note header badge needs a component: ${plugin}`);
	}
	if (noteHeaderBadgeRegistry.value.some(x => x.plugin === plugin)) {
		throw new Error(`Note header badge is already registered: ${plugin}`);
	}
	noteHeaderBadgeRegistry.value = [...noteHeaderBadgeRegistry.value, { ...badge, plugin }]
		.sort((a, b) => a.plugin < b.plugin ? -1 : a.plugin > b.plugin ? 1 : 0);
}

/** Returns the registered note header badges, ordered by plugin name. 反応する値から読むので、computed の中で呼べば登録に追従する。 */
export function noteHeaderBadges(): NoteHeaderBadgeRegistration[] {
	return noteHeaderBadgeRegistry.value;
}

/** Builds the shape a badge receives from a note of the API. */
export function toBadgeNote(note: { id: string; userId: string; user: { host: string | null }; visibility: BadgeNote['visibility']; localOnly?: boolean }): BadgeNote {
	return { id: note.id, userId: note.userId, userHost: note.user.host, visibility: note.visibility, localOnly: note.localOnly === true };
}

/** Returns the text next to the dialog's clear button, or null. footer が無ければ、値があるときだけ summary を使う。例外は null にする。 */
export function noteOptionFooter(option: NoteOptionRegistration, value: unknown, context: NoteOptionContext = noContext): string | null {
	if (option.footer == null) return noteOptionSummary(option, value ?? undefined, context);
	return textOf(() => option.footer?.(value, context));
}

/**
 * Returns the post form line of an option, or null. 値があれば summary、無ければ
 * 返信・引用のときだけ contextSummary (#160) を使う。要約が例外を投げたら、行を
 * 出さない (投稿は止めない)。
 */
export function noteOptionSummary(option: NoteOptionRegistration, value: unknown, context: NoteOptionContext = noContext): string | null {
	if (value !== undefined) return textOf(() => option.summary?.(value, context));
	if (context.replyId == null && context.quoteId == null) return null;
	return textOf(() => option.contextSummary?.(context));
}

function textOf(fn: () => string | null | undefined): string | null {
	try {
		const text = fn();
		return typeof text === 'string' && text !== '' ? text : null;
	} catch {
		return null;
	}
}

function registerNoteOption(plugin: string, option: NoteOptionDefinition): void {
	if (noteOptionRegistry.has(plugin)) {
		throw new Error(`Post form note option is already registered: ${plugin}`);
	}
	if (typeof option.label !== 'function' || option.component == null) {
		throw new Error(`Post form note option needs a label and a component: ${plugin}`);
	}
	noteOptionRegistry.set(plugin, { ...option, plugin });
}

/**
 * Returns the registered post form options the server accepts, ordered by
 * plugin name.
 *
 * **サーバーで有効なものだけを返す (#4202)。** frontend はビルドに含めた全部の
 * プラグインを起動するが、サーバーで無効にしたプラグイン (`enabled: false`) は
 * `pluginOptions` を受け取らない。ボタンを出すと、指定した投稿が毎回
 * `INVALID_PARAM` になり、端末に残る書きかけの投稿からも指定が戻る。受け取る
 * プラグインは meta の `noteDeliveryPlugins` で知る。古いサーバーや端末に残った
 * 古い meta で欠けているときは、どれも出さない。
 */
export function noteOptions(): NoteOptionRegistration[] {
	const accepted = instance.noteDeliveryPlugins ?? [];
	return [...noteOptionRegistry.values()]
		.filter(o => accepted.includes(o.plugin))
		.sort((a, b) => a.plugin < b.plugin ? -1 : a.plugin > b.plugin ? 1 : 0);
}

/**
 * Returns the option's label, or the plugin name when `label()` throws, so a
 * broken plugin cannot keep the post form from rendering (#4202).
 */
export function noteOptionLabel(option: NoteOptionRegistration): string {
	try {
		const label = option.label();
		return typeof label === 'string' ? label : option.plugin;
	} catch {
		return option.plugin;
	}
}

/** Reports whether a post form option value asks for anything. 判定が例外を投げたら、送る側 (設定済み) に倒す。 */
export function isNoteOptionSet(option: NoteOptionRegistration, value: unknown): boolean {
	if (option.isSet == null) return value != null;
	try {
		return option.isSet(value);
	} catch {
		return value != null;
	}
}

function registerPreviewProvider<T>(plugin: string, provider: PreviewProvider<T>): void {
	if (provider.id.length === 0 || provider.id.includes(':')) {
		throw new Error(`Invalid preview provider ID: ${provider.id}`);
	}

	const id = `${plugin}:${provider.id}`;
	if (previewRegistry.has(id)) {
		throw new Error(`Preview provider is already registered: ${id}`);
	}

	previewRegistry.set(id, {
		id,
		plugin,
		provider: provider as PreviewProvider,
	});
}

function registerPasteTextTransform(plugin: string, id: string, transform: PasteTextTransform, options?: PasteTextTransformOptions): void {
	if (typeof id !== 'string' || id.length === 0 || id.includes(':')) {
		throw new Error(`Invalid post form paste transform ID: ${id}`);
	}
	if (typeof transform !== 'function') {
		throw new Error(`Post form paste transform must be a function: ${plugin}:${id}`);
	}

	const namespacedID = `${plugin}:${id}`;
	if (pasteTransformRegistry.has(namespacedID)) {
		throw new Error(`Post form paste transform is already registered: ${namespacedID}`);
	}

	pasteTransformRegistry.set(namespacedID, { id: namespacedID, plugin, transform, options });
}

/** Applies registered transforms in stable namespaced-ID order. */
export function transformPastedText(text: string, runtime?: PasteTextTransformRuntime): TransformedPasteText {
	let current = text;
	let notification: string | undefined;
	const registrations = [...pasteTransformRegistry.values()].sort((a, b) => a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
	for (const registration of registrations) {
		const preferenceKey = registration.options?.enabledPreferenceKey;
		if (preferenceKey && runtime) {
			try {
				if (runtime.isPreferenceEnabled(preferenceKey) === false) continue;
			} catch {
				// An unavailable preference uses the declared default (enabled).
			}
		}
		const before = current;
		try {
			const transformed: unknown = registration.transform(current);
			if (typeof transformed !== 'string') {
				// A Promise is not supported, but consume a rejected one so a plugin
				// cannot create an unhandled rejection while the host keeps sync paste.
				try {
					if (transformed !== null && (typeof transformed === 'object' || typeof transformed === 'function') && typeof (transformed as { then?: unknown }).then === 'function') {
						void Promise.resolve(transformed).catch(() => {});
					}
				} catch {
					// Ignore invalid thenables without exposing clipboard data or errors.
				}
				if (_DEV_) console.warn(`[plugin:post-form-paste:${registration.id}] transform returned a non-string; keeping previous text`);
				continue;
			}
			current = transformed;
			if (current !== before && notification == null && registration.options?.notification != null) {
				try {
					const resolvedNotification = registration.options.notification();
					if (typeof resolvedNotification === 'string') notification = resolvedNotification;
				} catch {
					// Feedback is optional; never interrupt the user's paste.
				}
			}
		} catch {
			// Never log the exception: a plugin could include the pasted text in it.
			if (_DEV_) console.warn(`[plugin:post-form-paste:${registration.id}] transform failed; keeping previous text`);
		}
	}
	return { text: current, ...(notification ? { notification } : {}) };
}

/** Resolves one deterministic winner without performing provider I/O. */
export function resolvePreviewProvider(input: PreviewInput): PreviewRegistration | null {
	const matches: PreviewRegistration[] = [];
	for (const registration of previewRegistry.values()) {
		try {
			if (registration.provider.match(input)) matches.push(registration);
		} catch (err) {
			if (_DEV_) console.warn(`[preview:${registration.id}] matcher failed`, err);
		}
	}

	matches.sort((a, b) => {
		const priority = (b.provider.priority ?? 0) - (a.provider.priority ?? 0);
		return priority !== 0 ? priority : a.id < b.id ? -1 : 1;
	});

	if (matches.length > 1) {
		if (_DEV_) console.warn(`[preview] multiple providers matched; selected ${matches[0].id}; candidates: ${matches.map(match => match.id).join(', ')}`);
	}

	return matches[0] ?? null;
}

/**
 * Collects the pages declared by the given plugins.
 *
 * ルーターとナビが**モジュール読み込み時**に呼ぶ。`setup` の実行を待たないので、
 * 直接 URL を開いても解決できる。
 */
export function collectPages(plugins: PluginDefinition[], admin: boolean): PageRegistration[] {
	const out: PageRegistration[] = [];
	for (const p of plugins) {
		for (const page of p.pages ?? []) {
			if ((page.admin ?? false) !== admin) continue;
			out.push({ ...page, plugin: p.name, fullPath: pagePath(p.name, page.path) });
		}
	}
	return out;
}

/**
 * Whether a page path takes a parameter (`/user/:handle` など)。引数のある
 * ページはそのまま開けないので、メニューや一覧のリンクにしない。
 */
export function hasRouteParam(path: string): boolean {
	return path.split('/').some(seg => seg.startsWith(':'));
}

/** 公開ページのうち、明示的に「見つける」へ追加したものだけを返す。 */
export function collectExplorePages(plugins: PluginDefinition[]): PageRegistration[] {
	return collectPages(plugins, false).filter(page => page.explore && page.navTitle);
}

/**
 * 対象のポストの冒頭。本文は本体が32文字に縮めて残す。mediaCount はプラグインが
 * 件数を知らないとき null (0 は「メディアなし」)。
 */
export type PluginModerationLogPreview = { text: string; truncated: boolean; mediaCount: number | null };

/** One `pluginAction` row of the moderation log, as the admin page shows it. */
export type PluginModerationLogLine = {
	plugin: string;
	action: string;
	target: string;
	reason: string;
	details: Record<string, unknown>;
	preview: PluginModerationLogPreview | null;
};

/**
 * Builds the heading of a `pluginAction` moderation log row.
 *
 * `info.plugin` は本体が入れた値。表示名はそのプラグインが宣言したものだけを
 * 使う (別のプラグインの宣言で上書きされないように、名前で引く)。プラグインを
 * 外した後の行も読めるよう、見つからなければ名前をそのまま返す。
 */
export function describePluginModerationLog(plugins: PluginDefinition[], info: unknown): PluginModerationLogLine {
	const i = (info ?? {}) as { plugin?: unknown; action?: unknown; target?: unknown; reason?: unknown; details?: unknown; preview?: unknown };
	const text = (v: unknown): string => (typeof v === 'string' ? v : '');
	const plugin = text(i.plugin);
	const action = text(i.action);
	const labels = plugins.find(p => p.name === plugin)?.moderationLogActions ?? {};
	const label = Object.hasOwn(labels, action) ? labels[action] : action;
	const details = i.details != null && typeof i.details === 'object' && !Array.isArray(i.details) ? i.details as Record<string, unknown> : {};
	return { plugin, action: label, target: text(i.target), reason: text(i.reason), details, preview: readPreview(i.preview) };
}

function readPreview(v: unknown): PluginModerationLogPreview | null {
	if (v == null || typeof v !== 'object' || Array.isArray(v)) return null;
	const p = v as { text?: unknown; truncated?: unknown; mediaCount?: unknown };
	const count = p.mediaCount;
	return {
		text: typeof p.text === 'string' ? p.text : '',
		truncated: p.truncated === true,
		mediaCount: typeof count === 'number' && Number.isInteger(count) && count >= 0 ? count : null,
	};
}

export type TimelineRegistration = PluginTimeline & {
	plugin: string;
	/** 保存に使う識別子。`plugin:<プラグイン名>:<キー>`。 */
	id: `plugin:${string}`;
};

const timelineKeyPattern = /^[a-z0-9-]{1,64}$/;

export function pluginTimelineId(plugin: string, key: string): `plugin:${string}` {
	return `plugin:${plugin}:${key}`;
}

export function isPluginTimelineId(src: string): src is `plugin:${string}` {
	return src.startsWith('plugin:');
}

/**
 * Collects the timelines the given user may see, ordered by plugin name.
 *
 * キーの形が正しくないものや重複は捨てる(保存した値と照合できなくなるため)。
 */
export function collectTimelines(plugins: PluginDefinition[], me: SlotUser | null): TimelineRegistration[] {
	const out: TimelineRegistration[] = [];
	const seen = new Set<string>();
	for (const p of [...plugins].sort((a, b) => a.name.localeCompare(b.name))) {
		for (const tl of p.timelines ?? []) {
			const id = pluginTimelineId(p.name, tl.key);
			if (!timelineKeyPattern.test(tl.key) || seen.has(id)) continue;
			const visible = tl.available ? tl.available(me) : me != null;
			if (!visible) continue;
			seen.add(id);
			out.push({ ...tl, plugin: p.name, id });
		}
	}
	return out;
}

/** Finds a saved timeline id among the timelines the user may see. 無ければ null。 */
export function resolvePluginTimeline(plugins: PluginDefinition[], me: SlotUser | null, id: string): TimelineRegistration | null {
	if (!isPluginTimelineId(id)) return null;
	return collectTimelines(plugins, me).find(tl => tl.id === id) ?? null;
}

/** Fills in defaults and drops values the timeline no longer offers. */
export function timelineSettings(tl: PluginTimeline, saved: Record<string, string> | undefined): Record<string, string> {
	const out: Record<string, string> = {};
	for (const setting of tl.settings ?? []) {
		const value = saved?.[setting.key];
		const fallback = setting.default ?? setting.options[0]?.value;
		// moreOptions の値は、開いたときにしか分からないので、保存した値をそのまま渡す。
		if (value != null && (setting.options.some(o => o.value === value) || (setting.moreOptions != null && value !== ''))) {
			out[setting.key] = value;
		} else if (fallback != null) {
			out[setting.key] = fallback;
		}
	}
	return out;
}

/**
 * Builds the items of the timeline page's "…" menu for a plugin timeline's
 * settings (#94). 設定ごとに、選択肢を並べた子メニューを作る。デッキではカラムの
 * 設定から選ぶ値を、タブではここから選ぶ。
 */
export function pluginTimelineSettingItems(tl: PluginTimeline, saved: () => Record<string, string> | undefined, set: (key: string, value: string) => void): MenuItem[] {
	// 印は、メニューを開いたままでも選び直した値に付け替える (本体のメニューと同じく
	// computed で渡す)。開いたときの値で固めると、選び直した後も古い方に印が残り、
	// 印の付いた項目は押せないので元に戻せなくなる。
	const current = computed(() => timelineSettings(tl, saved()));
	const items = (options: PluginTimelineOption[], key: string): MenuItem[] => options.map(option => ({
		type: 'radioOption' as const,
		text: option.label,
		active: computed(() => current.value[key] === option.value),
		action: () => set(key, option.value),
	}));
	return (tl.settings ?? []).map(setting => ({
		type: 'parent' as const,
		text: setting.label,
		children: setting.moreOptions == null ? items(setting.options, setting.key) : async () => items(await timelineSettingOptions(setting), setting.key),
	}));
}

/**
 * Lists every option of a setting: options and, when it has them, the ones
 * moreOptions reads now. 読めなかったときは options だけにする。
 */
export async function timelineSettingOptions(setting: PluginTimelineSetting): Promise<PluginTimelineOption[]> {
	if (setting.moreOptions == null) return setting.options;
	const more = await setting.moreOptions().catch((err: unknown) => {
		console.error('[plugin] failed to load timeline setting options', err);
		return [];
	});
	return [...setting.options, ...more.filter(o => !setting.options.some(s => s.value === o.value))];
}

/** Returns the mounts registered for a slot, ordered by plugin name. */
export function slotMounts(name: SlotName): Registration[] {
	return registry.get(name) ?? [];
}

/**
 * Builds the `admin:abuse-report` slot context from an admin abuse report.
 *
 * 渡す値を決める場所を 1 か所にする。カードがそのまま report を渡すと、本文や
 * モデレーションノートまでプラグインへ渡る。
 */
export function abuseReportSlotContext(report: {
	id: string;
	targetUserId: string;
	reporterId: string;
	resolved: boolean;
	resolvedAs?: 'accept' | 'reject' | null;
}): SlotContext {
	return {
		report: {
			id: report.id,
			targetUserId: report.targetUserId,
			reporterId: report.reporterId,
			resolved: report.resolved,
			resolvedAs: report.resolvedAs ?? null,
		},
	};
}

function toSlotUser(v: { id: string; username: string; host: string | null } | null): SlotUser | null {
	if (v == null) return null;
	return { id: v.id, username: v.username, host: v.host };
}

/** pagePath namespaces a plugin's path so it cannot collide with mk-go's own. */
function pagePath(name: string, path: string): string {
	const rest = path === '/' ? '' : path;
	return `/plugin/${name}${rest}`;
}

type SensitiveMediaJudge = Pick<typeof import('@/utility/sensitive-file.js'), 'shouldHideSensitiveMediaByDefault' | 'canRevealSensitiveMedia'>;

// 判定のモジュールを読めなかったときの代わり。表示してしまう側には倒さない。
const fallbackSensitiveMediaJudge: SensitiveMediaJudge = {
	shouldHideSensitiveMediaByDefault: () => true,
	canRevealSensitiveMedia: async isSensitive => !isSensitive,
};

const importSensitiveMediaJudge = (): Promise<SensitiveMediaJudge> => import('@/utility/sensitive-file.js');
let sensitiveMediaJudgeImporter = importSensitiveMediaJudge;

async function loadSensitiveMediaJudge(): Promise<SensitiveMediaJudge> {
	try {
		return await sensitiveMediaJudgeImporter();
	} catch (err) {
		console.error('[plugin] failed to load the sensitive media settings', err);
		return fallbackSensitiveMediaJudge;
	}
}

/**
 * Whether value is a media URL of the plugin's own route (#153): same origin,
 * inside prefix, no escapes or dot segments, and one `_mu` signature.
 * `fetch` と同じ形の制限に、署名があることを足す。署名の正しさはバックエンドが見る。
 */
function isOwnPluginMediaURL(value: unknown, prefix: string): value is string {
	if (typeof value !== 'string' || !value.startsWith(prefix) || value.includes('#')) return false;
	const rawPath = value.split('?')[0];
	if (/[%\\\s]/.test(rawPath) || rawPath.split('/').some(segment => segment === '.' || segment === '..')) return false;
	let url: URL;
	try {
		url = new URL(value, window.location.origin);
	} catch {
		return false;
	}
	return url.origin === window.location.origin && url.pathname.startsWith(prefix) &&
		url.searchParams.getAll('_mu').length === 1 && url.searchParams.get('_mu') !== '' && !url.searchParams.has('i');
}

type PluginStreamConnection = {
	on(event: string, listener: (body: unknown) => void): void;
	off(event: string, listener: (body: unknown) => void): void;
	dispose(): void;
};

// プラグインごとに1つの接続を、聞いている人がいるあいだだけ持つ。
const pluginConnections = new Map<string, { connection: PluginStreamConnection; listeners: number }>();

function pluginEventsAvailable(): boolean {
	return $i != null && store.s.realtimeMode;
}

function listenPluginEvent(name: string, type: string, listener: (body: unknown) => void): () => void {
	// 未ログインではサーバーが断る。リアルタイムモードを切っている人には接続を張らない。
	if (!pluginEventsAvailable()) return () => {};
	let entry = pluginConnections.get(name);
	if (entry == null) {
		// misskey-js の Channels に無いチャンネルなので型を当て直す。
		entry = { connection: useStream().useChannel('plugin' as never, { name } as never) as unknown as PluginStreamConnection, listeners: 0 };
		pluginConnections.set(name, entry);
	}
	const current = entry;
	// 同じ関数を2度渡しても、片方を止めたときにもう片方が残るよう包む。
	const handler = (body: unknown): void => {
		try {
			listener(body);
		} catch (err) {
			console.error(`[plugin:${name}] event listener failed`, err);
		}
	};
	current.connection.on(type, handler);
	current.listeners++;
	let stopped = false;
	return () => {
		if (stopped) return;
		stopped = true;
		current.connection.off(type, handler);
		if (--current.listeners > 0) return;
		current.connection.dispose();
		pluginConnections.delete(name);
	};
}

function buildHost(name: string, sensitive: SensitiveMediaJudge): PluginHost {
	const pluginAPIPrefix = `/api/plugin/${name}/`;
	return {
		name,
		me: toSlotUser($i),
		preview: {
			register(provider) {
				registerPreviewProvider(name, provider);
			},
		},
		postForm: {
			registerPasteTransform(id, transform, options) {
				registerPasteTextTransform(name, id, transform, options);
			},
			registerNoteOption(option) {
				registerNoteOption(name, option);
			},
		},
		note: {
			registerHeaderBadge(badge) {
				registerNoteHeaderBadge(name, badge);
			},
		},
		events: {
			on(type, listener) {
				return listenPluginEvent(name, type, listener);
			},
			get available() {
				return pluginEventsAvailable();
			},
		},
		slot(slotName, renderer) {
			const list = registry.get(slotName) ?? [];
			list.push({ plugin: name, renderer });
			// 描画順をプラグイン名で固定する。登録順に依存させると、ビルドの
			// 都合で並びが変わる。
			list.sort((a, b) => a.plugin.localeCompare(b.plugin));
			registry.set(slotName, list);
		},
		api(endpoint, params, options) {
			// misskeyApi の型は既知のエンドポイント集合に閉じているが、
			// プラグインのエンドポイントはそこに無い。ここで境界を吸収する。
			return misskeyApi(endpoint as never, (params ?? {}) as never, undefined, options?.signal) as never;
		},
		async fetch(path, options) {
			if ($i?.token == null || $i.token === '') throw new Error('Plugin fetch requires authentication');
			const url = new URL(path, window.location.origin);
			const rawPath = path.split('?')[0];
			if (!path.startsWith(pluginAPIPrefix) || url.origin !== window.location.origin ||
				!url.pathname.startsWith(pluginAPIPrefix) || /[%\\\s#]/.test(rawPath) || path.includes('#') ||
				rawPath.split('/').some(segment => segment === '.' || segment === '..') || url.searchParams.has('i')) {
				throw new Error(`Plugin fetch must stay inside ${pluginAPIPrefix}`);
			}
			const headers = new Headers(options?.headers);
			headers.set('Authorization', `Bearer ${$i.token}`);
			return window.fetch(`${url.pathname}${url.search}`, {
				...options,
				mode: 'same-origin',
				credentials: 'omit',
				redirect: 'error',
				headers,
			});
		},
		async openMedia(items, initialId) {
			if (items.length === 0) return;
			// URL生成より前に全件を検証し、型不一致やSVGを表示対象にしない。
			for (const item of items) {
				if (item.blob == null && item.url != null) {
					// 再生用の URL (#153) は、自分のルートの、署名の付いたものだけ。
					// 中身の型はバックエンドの応答 (BrowserSafeContentType) が決めるので、
					// 画像は受けない (画像は blob で渡せば足りる)。
					if (!['video', 'audio'].includes(item.type) || !isOwnPluginMediaURL(item.url, pluginAPIPrefix)) {
						throw new Error(`Plugin media ${item.id} has an invalid media URL`);
					}
					continue;
				}
				const mime = item.blob instanceof Blob ? item.blob.type.split(';')[0].trim().toLowerCase() : '';
				if (!['image', 'video', 'audio'].includes(item.type) || !mime.startsWith(`${item.type}/`) || !FILE_TYPE_BROWSERSAFE.includes(mime)) {
					throw new Error(`Plugin media ${item.id} has an invalid MIME type`);
				}
			}
			const objectUrls: string[] = [];
			let revoked = false;
			const revoke = (): void => {
				if (revoked) return;
				revoked = true;
				for (const url of objectUrls) URL.revokeObjectURL(url);
			};
			try {
				const contents = items.map<Content>(item => {
					if (item.blob == null) {
						return {
							id: item.id, type: item.type, url: item.url, width: item.width, height: item.height,
							filename: item.filename, alt: item.alt, isSensitive: item.isSensitive === true,
						};
					}
					const url = URL.createObjectURL(item.blob);
					objectUrls.push(url);
					return {
						id: item.id, type: item.type, url, thumbnailUrl: item.type === 'image' ? url : undefined,
						width: item.width, height: item.height, filename: item.filename, alt: item.alt,
						isSensitive: item.isSensitive === true,
					};
				});
				const os = await import('@/os.js');
				const { dispose } = await os.popupAsyncWithDialog(import('@/components/MkLightbox.vue').then(module => module.default), {
					defaultIndex: Math.max(0, contents.findIndex(content => content.id === initialId)),
					contents,
					initiallyRevealedContentIds: items.filter(item => item.initiallyRevealed === true).map(item => item.id),
				}, {
					closed: () => { dispose(); revoke(); },
				});
			} catch (err) {
				revoke();
				throw err;
			}
		},
		shouldHideSensitiveMedia(isSensitive) {
			return sensitive.shouldHideSensitiveMediaByDefault(isSensitive === true);
		},
		canRevealSensitiveMedia(isSensitive) {
			return sensitive.canRevealSensitiveMedia(isSensitive === true);
		},
	};
}

/**
 * Launches every server plugin bundled into this build.
 *
 * **1 つが失敗しても他を止めない。** プラグインの不具合でクライアント全体が
 * 起動しなくなる方が損害が大きい。
 */
export async function launchServerPlugins(plugins: PluginDefinition[]): Promise<void> {
	if (plugins.length === 0) return;
	// 判定は設定とダイアログ (`@/os.js`) を読むので、モジュールの読み込みでは import しない。
	// 同期で呼べるよう、setup より前に 1 回だけ読む。読めなくても、プラグインの起動は止めない。
	const sensitive = await loadSensitiveMediaJudge();
	for (const p of plugins) {
		try {
			await p.setup(buildHost(p.name, sensitive));
		} catch (err) {
			console.error(`[plugin:${p.name}] setup failed`, err);
		}
	}
}

/** Test hook: clears registered slots. */
export function _resetSlotsForTest(): void {
	registry.clear();
}

/** Test hook: clears registered preview providers. */
export function _resetPreviewsForTest(): void {
	previewRegistry.clear();
}

/** Test hook: replaces how the sensitive media judge is loaded. Pass null to restore it. */
export function _setSensitiveMediaImporterForTest(importer: (() => Promise<SensitiveMediaJudge>) | null): void {
	sensitiveMediaJudgeImporter = importer ?? importSensitiveMediaJudge;
}

/** Test hook: clears registered post form paste transforms. */
export function _resetPasteTransformsForTest(): void {
	pasteTransformRegistry.clear();
}

/** Test hook: clears registered post form note options. */
export function _resetNoteOptionsForTest(): void {
	noteOptionRegistry.clear();
}

/** Test hook: clears registered note header badges. */
export function _resetNoteHeaderBadgesForTest(): void {
	noteHeaderBadgeRegistry.value = [];
}
