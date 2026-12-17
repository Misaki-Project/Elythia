/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

// ユーザーごとの購読と購読の履歴 (モデレーションの画面) で使う型と呼び方。

export type UserSubscription = {
	xUserId: string;
	handle: string;
	displayName?: string;
	status: string;
	subscribedAt: string;
	lastPolledAt?: string;
	lastError?: string;
	gapDetectedAt?: string;
	blocked?: boolean;
};

export type SubscriptionLogEntry = {
	id: string;
	xUserId: string;
	handle: string;
	action: 'subscribe' | 'unsubscribe' | 'approved' | 'rejected' | 'removed';
	status?: string;
	actor: string;
	at: string;
};

export const statusLabels: Record<string, string> = { approved: '承認済み', pending: '承認待ち', rejected: '却下' };

export function describeLogEntry(entry: SubscriptionLogEntry): string {
	switch (entry.action) {
		case 'subscribe': return entry.status === 'pending' ? '購読した(承認待ち)' : '購読した';
		case 'unsubscribe': return '購読を解除した';
		case 'approved': return '購読が承認された';
		case 'rejected': return '購読が却下された';
		case 'removed': return 'モデレーターが購読を外した';
	}
	return entry.action;
}

export function adminUserSubscriptionsPath(userId: string): string {
	return `/admin/plugin/x-mirror/user/${encodeURIComponent(userId)}/subscriptions`;
}

export function adminUserHistoryPath(userId: string): string {
	return `/admin/plugin/x-mirror/user/${encodeURIComponent(userId)}/history`;
}
