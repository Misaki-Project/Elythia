/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { describe, expect, it, vi } from 'vitest';
import { defineComponent } from 'vue';

const Page = defineComponent({ name: 'PluginTestPage', render: () => null });

vi.mock('@/i.js', () => ({ $i: null, iAmModerator: false, iAmAdmin: false }));
vi.mock('@/server-plugins.generated.js', () => ({
	serverPlugins: [
		{ name: 'login-test', pages: [{ path: '/private', component: Page, navTitle: 'Private', loginRequired: true }] },
		{ name: 'open-test', pages: [{ path: '/public', component: Page, navTitle: 'Public' }] },
	],
}));

describe('plugin pages that require login', () => {
	it('registers loginRequired on the route so guests get the login prompt', async () => {
		const { createRouter } = await import('@/router.js');
		const privateRouter = createRouter('/plugin/login-test/private');
		privateRouter.init();
		expect(privateRouter.current.route.loginRequired).toBe(true);
		expect(privateRouter.current.props.get('showLoginPopup')).toBe(true);
		const publicRouter = createRouter('/plugin/open-test/public');
		publicRouter.init();
		expect(publicRouter.current.route.loginRequired).toBe(false);
		expect(publicRouter.current.props.get('showLoginPopup')).toBeUndefined();
	});

	it('hides the nav item of a login-only page from guests', async () => {
		const { navbarItemDef } = await import('@/navbar.js');
		// navbarItemDef は reactive なので、computed は値に展開されて読める。
		expect(navbarItemDef['plugin:login-test'].show as unknown).toBe(false);
		expect(navbarItemDef['plugin:open-test'].show).toBeUndefined();
	});
});
