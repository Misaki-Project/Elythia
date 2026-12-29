/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { definePlugin } from '@/plugin-api.js';
import { initApi, isAvailable } from './host.js';
import { messages } from './messages.js';
import { describeInheritance, describeTargets, isSet, summarize } from './option.js';
import TargetsBadge from './TargetsBadge.vue';
import TargetsEditor from './TargetsEditor.vue';

export default definePlugin({
	name: 'delivery-targets',
	async setup(host) {
		initApi(host.api);
		// バックエンドが止まっていれば、選んでも投稿が INVALID_PARAM で失敗する。
		if (!await isAvailable(host.api)) return;
		// 投稿フォームのフッターにボタンを出す。選んだ値は notes/create の
		// pluginOptions["delivery-targets"] として送られ、バックエンドが保存する。
		host.postForm.registerNoteOption({
			icon: 'ti ti-truck-delivery',
			label: () => messages.title,
			component: TargetsEditor,
			isSet,
			// 投稿フォームと指定のダイアログに、絞り方とサーバー数・フォロワー数の1行を出す (#67)。
			summary: summarize,
			// 指定のダイアログのクリアの横に、今回の投稿で連合する・しない先を2行で出す。
			footer: describeTargets,
			// 絞ったノートへの返信・引用では、指定しなくても絞りを引き継ぐことを出す (#161)。
			contextSummary: describeInheritance,
		});
		// 絞ったノートのヘッダーにバッジを出す。
		host.note.registerHeaderBadge({ component: TargetsBadge });
	},
});
