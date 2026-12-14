/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { describe, expect, it, vi } from 'vitest';
import { hasRouteParam } from '@/plugin-api.js';

vi.mock('@/utility/misskey-api.js', () => ({ misskeyApi: vi.fn() }));
vi.mock('@/i.js', () => ({ $i: null, iAmModerator: false, iAmAdmin: false }));
vi.mock('@/router.js', () => ({ useRouter: vi.fn() }));

describe('引数のあるプラグインのページ', () => {
	it('パスの区切りの中に引数があるものだけを見分ける', () => {
		expect(hasRouteParam('/plugin/x-mirror/account/:xUserId')).toBe(true);
		expect(hasRouteParam('/plugin/x-mirror/user/:handle/posts')).toBe(true);
		expect(hasRouteParam('/plugin/x-mirror')).toBe(false);
		expect(hasRouteParam('/plugin/x-mirror/subscriptions')).toBe(false);
		// 区切りの途中のコロンは引数ではない。
		expect(hasRouteParam('/plugin/x-mirror/a:b')).toBe(false);
	});
});
