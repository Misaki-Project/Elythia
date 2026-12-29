/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { lang } from '@@/js/config.js';

type Source = 'reply' | 'quote' | 'both';
const jaSource = (from: Source) => ({ reply: '返信先', quote: '引用元', both: '返信先と引用元' })[from];
const jaWhen = (from: Source) => from === 'quote' ? '引用すると、' : '';
const enWhen = (from: Source) => from === 'quote' ? ' when you quote it' : '';
const enSource = (from: Source) => ({ reply: 'the replied note', quote: 'the quoted note', both: 'the replied and quoted notes' })[from];

const ja = {
	title: '配送先のサーバー',
	include: '指定したサーバーにだけ配送',
	exclude: '指定したサーバーには配送しない',
	includeCaption: 'ここに無いサーバーには届かず、照会されても見せません。指定しないと、すべてのサーバーに配送します。',
	excludeCaption: 'ここにあるサーバーには届かず、照会されても見せません。指定しないと、すべてのサーバーに配送します。',
	noteCaption: 'リレーには流しません。照会してきたサーバーは、署名かUser-Agentで判定します。',
	followerHostsCaption: '配送が届くのは、フォロワーのいるサーバーだけです。応答しないサーバーは出していません。',
	followerHostsEmpty: 'リモートのフォロワーはいません',
	followerHostsFailed: '一覧を読めませんでした。上の欄から入力して選べます。',
	followerHostsTruncated: 'フォロワーが多いため、一部のサーバーだけを出しています。',
	followerCount: (n: number) => `${n}人のフォロワー`,
	noFollowers: 'フォロワーはいません',
	search: '検索',
	searchResults: (n: number, total: number) => `${total}件中${n}件`,
	expandSearch: '一覧に無いサーバーも検索する',
	searchEmpty: '見つかりませんでした',
	searchEmptyExpand: '一覧に見つかりません。「一覧に無いサーバーも検索する」で探せます',
	summary: (include: boolean, servers: number, followers: number | null) => `${include ? '指定したサーバーにだけ配送' : '指定したサーバーには配送しない'}: ${servers}サーバー${followers == null || followers === 0 ? '' : `・${followers}人のフォロワー`}`,
	footerAll: 'すべてのサーバーで連合できます。',
	footer: (include: boolean, servers: number, followers: number | null) => `${servers}サーバー${followers == null || followers === 0 ? '' : ` ・ ${followers}人のフォロワー`}のみ\n今回の投稿において${include ? '連合されます。' : '連合されなくなります。'}`,
	nowhere: 'どのサーバーとも連合されません。',
	// 引用のフォームは、本文を書かずに投稿するとリノートになり、引き継がない。
	inherits: (from: Source) => `${jaWhen(from)}${jaSource(from)}の配送制限を引き継ぎます`,
	inheritsDetail: (from: Source, detail: string) => `${jaWhen(from)}${jaSource(from)}の配送制限を引き継ぎます: ${detail}`,
	inheritsToo: (from: Source) => `${jaWhen(from)}${jaSource(from)}の配送制限も加わります。`,
	badgeInherited: '返信先や引用元の配送制限を引き継いでいます',
	badge: '配送先を制限しています',
	badgeInclude: '指定したサーバーにだけ配送',
	badgeExclude: '指定したサーバーには配送しない',
	presetNone: 'プリセットを使わない',
	presetOverLimit: '上限を超えたため選べません',
	presetCountLabel: '登録プリセット数: ',
	presetCountUnit: (limit: number) => `${limit} 件`,
	presetOverLimitWarning: '登録数が上限を超えている為、一部選択できません。',
	presetSave: '保存',
	presetDelete: '削除',
	presetName: 'プリセットの名前',
	presetSaveConfirm: 'この名前で保存',
	presetCancel: 'やめる',
	presetSaveNeedsHosts: 'サーバーを選んでから保存してください',
	presetLimit: (limit: number) => limit === 0 ? 'プリセットを保存できません' : `プリセットは${limit}件まで保存できます`,
	presetFailed: 'プリセットを保存できませんでした',
	presetDeleteFailed: 'プリセットを削除できませんでした',
	presetsFailed: 'プリセットを読めませんでした',
};

const en: typeof ja = {
	title: 'Servers to deliver to',
	include: 'Deliver only to these servers',
	exclude: 'Do not deliver to these servers',
	includeCaption: 'Servers not listed here neither receive the note nor see it when they look it up. With no server listed, it is delivered everywhere.',
	excludeCaption: 'Servers listed here neither receive the note nor see it when they look it up. With no server listed, it is delivered everywhere.',
	noteCaption: 'The note is not sent to relays. Servers that look it up are identified by their signature or User-Agent.',
	followerHostsCaption: 'Notes are delivered only to servers where you have followers. Servers that do not respond are left out.',
	followerHostsEmpty: 'You have no remote followers',
	followerHostsFailed: 'Could not load the list. You can still type a server above.',
	followerHostsTruncated: 'You have many followers, so only some servers are listed.',
	followerCount: (n: number) => `${n} ${n === 1 ? 'follower' : 'followers'}`,
	noFollowers: 'No followers',
	search: 'Search',
	searchResults: (n: number, total: number) => `${n} of ${total}`,
	expandSearch: 'Also search servers not in the list',
	searchEmpty: 'Nothing found',
	searchEmptyExpand: 'Not in the list. Turn on "Also search servers not in the list" to look further',
	summary: (include: boolean, servers: number, followers: number | null) => `${include ? 'Only to' : 'Not to'} ${servers} ${servers === 1 ? 'server' : 'servers'}${followers == null || followers === 0 ? '' : ` (${followers} ${followers === 1 ? 'follower' : 'followers'})`}`,
	footerAll: 'The note can federate with every server.',
	footer: (include: boolean, servers: number, followers: number | null) => `Only ${servers} ${servers === 1 ? 'server' : 'servers'}${followers == null || followers === 0 ? '' : ` (${followers} ${followers === 1 ? 'follower' : 'followers'})`}\n${include ? 'will receive this note.' : 'will not receive this note.'}`,
	nowhere: 'The note will not federate with any server.',
	inherits: (from: Source) => `Inherits the delivery limit of ${enSource(from)}${enWhen(from)}`,
	inheritsDetail: (from: Source, detail: string) => `Inherits the delivery limit of ${enSource(from)}${enWhen(from)}: ${detail}`,
	inheritsToo: (from: Source) => `The delivery limit of ${enSource(from)} also applies${enWhen(from)}.`,
	badgeInherited: 'Inherits the delivery limit of the replied or quoted note',
	badge: 'Delivery to servers is limited',
	badgeInclude: 'Delivered only to these servers',
	badgeExclude: 'Not delivered to these servers',
	presetNone: 'No preset',
	presetOverLimit: 'Over the limit (cannot be selected)',
	presetCountLabel: 'Saved presets: ',
	presetCountUnit: (limit: number) => `${limit}`,
	presetOverLimitWarning: 'You have more presets than your limit, so some cannot be selected.',
	presetSave: 'Save',
	presetDelete: 'Delete',
	presetName: 'Preset name',
	presetSaveConfirm: 'Save with this name',
	presetCancel: 'Cancel',
	presetSaveNeedsHosts: 'Choose servers before saving',
	presetLimit: (limit: number) => limit === 0 ? 'You cannot save presets' : `You can save up to ${limit} presets`,
	presetFailed: 'Could not save the preset',
	presetDeleteFailed: 'Could not delete the preset',
	presetsFailed: 'Could not load the presets',
};

export const messages = lang.startsWith('ja') ? ja : en;
