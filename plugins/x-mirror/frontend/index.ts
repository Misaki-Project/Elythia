/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { api, initApi } from './api.js';
import XTimeline from './XTimeline.vue';
import DetailPage from './DetailPage.vue';
import ProfilePage from './ProfilePage.vue';
import SubscriptionsPage from './SubscriptionsPage.vue';
import AdminPage from './AdminPage.vue';
import AdminAccountPage from './AdminAccountPage.vue';
import AdminAccountsPage from './AdminAccountsPage.vue';
import AdminPendingPage from './AdminPendingPage.vue';
import AdminFetchPage from './AdminFetchPage.vue';
import AdminUserHistoryPage from './AdminUserHistoryPage.vue';
import AdminUserSubscriptionsPage from './AdminUserSubscriptionsPage.vue';
import UserSubscriptionsCard from './UserSubscriptionsCard.vue';
import type { Subscription } from './api.js';
import { definePlugin } from '@/plugin-api.js';

// 更新の間隔は購読者の最終アクティブ時刻で決まるので、開いている間は
// ときどき知らせる。タブが裏にあるときは送らない。
const activityInterval = 5 * 60 * 1000;

export default definePlugin({
	name: 'x-mirror',
	// サーバー側の plugin.LogModeration に渡す Action の表示名(モデレーションログの見出し)。
	moderationLogActions: {
		hidePost: 'Xのポストを非表示',
		unhidePost: 'Xのポストを表示に戻す',
		blockAccount: 'Xアカウントの取得を停止',
		unblockAccount: 'Xアカウントの取得を再開',
		approveAccount: 'Xアカウントの購読を承認',
		rejectAccount: 'Xアカウントの購読を却下',
		removeSubscriber: 'Xアカウントの購読者を解除',
		setAllTimeline: 'Xアカウントの「すべて」への表示を変更',
		updateSettings: 'x-mirrorの設定を変更',
	},
	pages: [
		// ログインしていない人には、ポストも購読も見せない(API も 401 で断る)。
		{ path: '/post/:postId', component: DetailPage, loginRequired: true },
		{ path: '/user/:handle', component: ProfilePage, loginRequired: true },
		{ path: '/subscriptions', component: SubscriptionsPage, navTitle: 'Xの購読', navIcon: 'ti ti-brand-x', loginRequired: true },
		{ path: '/', component: AdminPage, admin: true, navTitle: 'Xの購読', navIcon: 'ti ti-brand-x' },
		// Xアカウントごとのモデレーションの画面。一覧とプロフィールの「…」から開く。
		{ path: '/account/:xUserId', component: AdminAccountPage, admin: true },
		{ path: '/accounts', component: AdminAccountsPage, admin: true },
		{ path: '/pending', component: AdminPendingPage, admin: true },
		{ path: '/fetches', component: AdminFetchPage, admin: true },
		{ path: '/user/:userId/subscriptions', component: AdminUserSubscriptionsPage, admin: true },
		{ path: '/user/:userId/history', component: AdminUserHistoryPage, admin: true },
	],
	// ホーム・ローカルなどと並ぶタブと、デッキの専用カラムに出す (#75)。
	timelines: [{
		key: 'x',
		title: 'X',
		icon: 'ti ti-brand-x',
		component: XTimeline,
		settings: [{
			key: 'scope',
			label: '表示する範囲',
			options: [{ value: 'subscribed', label: '購読中' }, { value: 'all', label: 'すべて' }],
		}, {
			// タブでは「…」から、デッキではカラムの設定から選ぶ (#94)。
			key: 'reposts',
			label: 'リポスト',
			options: [{ value: 'show', label: '表示する' }, { value: 'hide', label: '表示しない' }],
		}, {
			key: 'replies',
			label: '返信',
			options: [{ value: 'show', label: '表示する' }, { value: 'hide', label: '表示しない' }],
		}, {
			// 購読中のアカウントから1つ選ぶと、そのアカウントのポストとリポストだけを出す。
			// 一覧は人によって違うので、メニューを開くたびに読む。値はIDで、改名しても追う。
			key: 'account',
			label: 'アカウント',
			options: [{ value: '', label: '購読中のすべて' }],
			moreOptions: async () => {
				const me = await api<{ subscriptions: Subscription[] }>('me');
				return me.subscriptions.filter(s => s.status === 'approved').map(s => ({ value: s.xUserId, label: `@${s.handle}` }));
			},
		}],
		// Xのタイムラインはノートを書く場所ではないので、上の投稿フォームを出さない (#94)。
		postForm: false,
	}],
	setup(host) {
		initApi(host);
		// モデレーションの画面 (ユーザー) に、その人のXの購読と履歴を出す。
		host.slot('admin:user', { component: UserSubscriptionsCard });
		if (host.me == null) return;
		const ping = (): void => {
			if (window.document.visibilityState !== 'visible') return;
			api('activity').catch(() => undefined);
		};
		ping();
		window.setInterval(ping, activityInterval);
		window.document.addEventListener('visibilitychange', ping);
	},
});
