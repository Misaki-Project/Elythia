/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { expect, test } from 'vitest';
import { classLabel, kindLabel, sourceSeries } from './fetches.js';

test('draws every source, with zeros for the ones without records', () => {
	const counts = { times: ['2026-12-20T00:00:00Z', '2026-12-20T01:00:00Z'], sources: { xapi: { requests: [3, 4], errors: [0, 1] } } };
	expect(sourceSeries(counts, 'requests')).toEqual([{ label: 'FxTwitter', data: [0, 0] }, { label: 'X API', data: [3, 4] }]);
	expect(sourceSeries(counts, 'errors')[1].data).toEqual([0, 1]);
});

test('shows unknown kinds and classes as they are', () => {
	expect(classLabel('upstream_429')).toBe('回数の制限(429)');
	expect(classLabel('new_class')).toBe('new_class');
	expect(kindLabel('feed')).toBe('新しいポストの確認');
	expect(kindLabel('other')).toBe('other');
});
