/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { describe, expect, test } from 'vitest';
import { serverRows, withFound } from './rows.js';

const followers = [
	{ host: 'a.example', count: 3, name: 'Alpha' },
	{ host: 'b.example', count: 1, name: null },
];

describe('delivery-targets serverRows', () => {
	test('puts servers chosen by hand first, then the followers\' servers', () => {
		expect(serverRows(followers, ['z.example', 'a.example'], '')).toEqual([
			{ host: 'z.example', name: null, count: null },
			{ host: 'a.example', name: 'Alpha', count: 3 },
			{ host: 'b.example', name: null, count: 1 },
		]);
	});

	test('filters by host or name, ignoring case and spaces', () => {
		expect(serverRows(followers, [], ' ALP ').map(r => r.host)).toEqual(['a.example']);
		expect(serverRows(followers, [], 'b.ex').map(r => r.host)).toEqual(['b.example']);
		expect(serverRows(followers, ['z.example'], 'z').map(r => r.host)).toEqual(['z.example']);
		expect(serverRows(followers, [], 'nothing')).toEqual([]);
	});
});

describe('delivery-targets withFound', () => {
	const rows = serverRows(followers, [], '');

	test('adds the servers found by the wider search after the list, without duplicates', () => {
		const got = withFound(rows, [{ host: 'a.example', name: 'Alpha' }, { host: 'c.example', name: 'C' }], 'zz');
		expect(got.map(r => r.host)).toEqual(['a.example', 'b.example', 'c.example']);
		expect(got[2]).toEqual({ host: 'c.example', name: 'C', count: null });
	});

	test('adds what was typed when it looks like a host', () => {
		expect(withFound(rows, [], 'https://New.Example/@x').map(r => r.host)).toEqual(['a.example', 'b.example', 'new.example']);
		expect(withFound(rows, [], 'new')).toEqual(rows);
		expect(withFound(rows, [], 'a.example')).toEqual(rows);
	});
});

describe('delivery-targets serverRows names', () => {
	test('shows the name found by the wider search on a chosen server', () => {
		const names = new Map([['z.example', 'Zeta']]);
		expect(serverRows(followers, ['z.example'], '', names)[0]).toEqual({ host: 'z.example', name: 'Zeta', count: null });
		expect(serverRows(followers, ['z.example'], 'zet', names).map(r => r.host)).toEqual(['z.example']);
	});
});
