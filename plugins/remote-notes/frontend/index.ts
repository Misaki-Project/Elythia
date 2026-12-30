/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { initApi } from './api.js';
import AdminPage from './AdminPage.vue';
import { definePlugin } from '@/plugin-api.js';

export default definePlugin({
	name: 'remote-notes',
	pages: [
		{ path: '/', component: AdminPage, admin: true, navTitle: 'リモートのノート', navIcon: 'ti ti-trophy' },
	],
	setup(host) {
		initApi(host.api);
	},
});
