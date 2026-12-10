/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { describe, expect, test } from 'vitest';
import { targetsTitle } from './badge.js';
import { messages } from './messages.js';

describe('delivery-targets badge title', () => {
	test('nothing for a note that is not narrowed', () => {
		expect(targetsTitle(null)).toBe('');
	});

	test('only that it is limited, for someone who does not get the targets', () => {
		expect(targetsTitle({})).toBe(messages.badge);
		expect(targetsTitle({ mode: 'include' })).toBe(messages.badge);
	});

	test('the mode and the servers, with their names, for the author and moderators', () => {
		expect(targetsTitle({ mode: 'include', hosts: [{ host: 'a.example', name: 'Alpha' }, { host: 'b.example', name: null }] }))
			.toBe(`${messages.badgeInclude}:\nAlpha (a.example)\nb.example`);
		expect(targetsTitle({ mode: 'exclude', hosts: [{ host: 'c.example', name: null }] }))
			.toBe(`${messages.badgeExclude}:\nc.example`);
	});
});
