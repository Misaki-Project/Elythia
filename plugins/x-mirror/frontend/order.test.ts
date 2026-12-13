/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { expect, test } from 'vitest';
import { xRenoteVisibility } from './api.js';

// 宛先を指定する公開範囲は、Xのポストのリノートではフォロワー限定にする (#93)。
test('renotes of X posts never use the specified visibility', () => {
	expect(xRenoteVisibility('specified')).toBe('followers');
	expect(xRenoteVisibility('home')).toBe('home');
	expect(xRenoteVisibility('public')).toBe('public');
});
