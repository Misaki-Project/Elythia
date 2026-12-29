/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { api } from './api.js';
import type { AllTimeline, Badge, Block } from './api.js';
import { alert, confirm, form } from '@/plugin-api.js';

// プロフィールの「…」とアカウントのモデレーションの画面で、同じ聞き方をする。
// 変えたら true(呼び出し元が読み直す)。

export const adminAccountsPath = '/admin/plugin/x-mirror/accounts';
export const adminPendingPath = '/admin/plugin/x-mirror/pending';
export const adminFetchPath = '/admin/plugin/x-mirror/fetches';

export function adminAccountPath(xUserId: string): string {
	return `/admin/plugin/x-mirror/account/${encodeURIComponent(xUserId)}`;
}

// 止めると、投稿もプロフィールも取りに行かず、表示もしない。
// 理由と削除の有無は、本体のフォームのダイアログで聞く (#94)。
export async function blockAccount(handle: string): Promise<boolean> {
	const answers = await form(`@${handle} の取得を止める`, {
		reason: { type: 'string', label: '理由(モデレーターにだけ表示)', description: '権利者からの申し立てなどで、このアカウントの投稿とプロフィールを取得・表示しないようにします。' },
		purge: { type: 'boolean', label: '保存済みのポストとプロフィールも削除する', description: 'オンにすると戻せません。オフなら非表示にするだけで、再開すると元に戻ります。', default: false },
	});
	if (answers == null) return false;
	if (answers.purge && !await confirm({ type: 'warning', title: '保存済みのポストとプロフィールを削除します', text: '削除したものは、取得を再開しても戻りません。', okText: '止めて削除する' })) return false;
	return run('admin/blocks/add', { handle, reason: answers.reason.trim().slice(0, 500), purge: answers.purge });
}

// IDで止めたものはIDで、IDの分からないままハンドルで止めたものはハンドルで外す。
export async function unblockAccount(handle: string, blocked: Block | undefined): Promise<boolean> {
	if (!await confirm({ title: `@${handle} の取得を再開する`, text: '止めたときに非表示にしたポストも、表示に戻ります(削除したものは戻りません)。', okText: '再開する' })) return false;
	return run('admin/blocks/remove', blocked?.xUserId != null ? { xUserId: blocked.xUserId } : { handle });
}

// 「すべて」のタイムラインに出す条件の、バッジの呼び方 (#169)。
export const badgeItems: { value: Badge; label: string }[] = [
	{ value: 'government', label: '政府・行政機関(灰)' },
	{ value: 'organization', label: '組織(金)' },
	{ value: 'individual', label: '個人(青)' },
	{ value: 'none', label: 'バッジなし' },
];

export const allTimelineItems: { value: AllTimeline; label: string }[] = [
	{ value: 'default', label: '既定(バッジの条件どおり)' },
	{ value: 'always', label: '常に出す' },
	{ value: 'never', label: '出さない' },
];

export function setAllTimeline(xUserId: string, allTimeline: AllTimeline): Promise<boolean> {
	return run('admin/account/all-timeline', { xUserId, allTimeline });
}

async function run(endpoint: string, params: Record<string, unknown>): Promise<boolean> {
	try {
		await api(endpoint, params);
		return true;
	} catch {
		void alert({ type: 'error', text: '変更できませんでした' });
		return false;
	}
}
