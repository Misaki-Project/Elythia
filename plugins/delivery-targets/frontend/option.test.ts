/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { afterEach, beforeEach, describe, expect, test } from 'vitest';
import { addHosts, combine, describeInheritance, describeTargets, emptyOption, inheritance, isSet, MAX_HOSTS, normalizeHost, removeHost, setHost, summarize, toOption } from './option.js';
import { messages } from './messages.js';
import { _resetNoteTargetsForTest, followerCounts, initApi, noteTargets } from './host.js';

describe('delivery-targets option', () => {
	test('isSet sends only lists with servers, in either mode', () => {
		expect(isSet(null)).toBe(false);
		expect(isSet(undefined)).toBe(false);
		expect(isSet('x')).toBe(false);
		expect(isSet({ mode: 'include', hosts: [] })).toBe(false);
		expect(isSet({ mode: 'include', hosts: ['a.example'] })).toBe(true);
		expect(isSet({ mode: 'exclude', hosts: [] })).toBe(false);
		expect(isSet({ mode: 'exclude', hosts: ['a.example'] })).toBe(true);
	});

	test('toOption falls back to an empty include list', () => {
		expect(toOption(null)).toEqual(emptyOption());
		expect(toOption({ mode: 'bogus', hosts: ['a.example', 1] })).toEqual({ mode: 'include', hosts: ['a.example'] });
		expect(toOption({ mode: 'exclude', hosts: 'a.example' })).toEqual({ mode: 'exclude', hosts: [] });
	});

	test('normalizeHost takes the host of a URL and drops decorations', () => {
		expect(normalizeHost(' Remote.Example. ')).toBe('remote.example');
		expect(normalizeHost('@remote.example')).toBe('remote.example');
		expect(normalizeHost('https://remote.example:8443/@user')).toBe('remote.example:8443');
		// 既定のポートは落とす (バックエンドの NormalizeHost と同じ形にする)。
		expect(normalizeHost('http://remote.example:80/@user')).toBe('remote.example');
		expect(normalizeHost('https://remote.example:443/@user')).toBe('remote.example');
		expect(normalizeHost('http://remote.example:443/')).toBe('remote.example:443');
		expect(normalizeHost('')).toBeNull();
		expect(normalizeHost('a b')).toBeNull();
		expect(normalizeHost('a/b')).toBeNull();
		expect(normalizeHost('http://[bad')).toBeNull();
	});

	test('addHosts splits, normalizes, deduplicates and caps the list', () => {
		const added = addHosts(emptyOption(), 'a.example, B.example\nhttps://a.example/x、c.example');
		expect(added.hosts).toEqual(['a.example', 'b.example', 'c.example']);
		const many = Array.from({ length: MAX_HOSTS + 5 }, (_, i) => `h${i}.example`).join(' ');
		expect(addHosts(emptyOption(), many).hosts).toHaveLength(MAX_HOSTS);
		expect(removeHost(added, 'b.example').hosts).toEqual(['a.example', 'c.example']);
	});

	test('setHost toggles one host in the same form as typing it', () => {
		const on = setHost(emptyOption(), 'A.Example', true);
		expect(on.hosts).toEqual(addHosts(emptyOption(), 'A.Example').hosts);
		expect(setHost(on, 'a.example', true).hosts).toEqual(['a.example']);
		expect(setHost(on, 'A.Example', false).hosts).toEqual([]);
		expect(setHost(on, 'a b', false)).toBe(on);
	});

	test('summarize describes only a set value', () => {
		expect(summarize(null)).toBeNull();
		expect(summarize({ mode: 'exclude', hosts: [] })).toBeNull();
		expect(summarize({ mode: 'include', hosts: ['a.example', 'b.example'] })).toBe(messages.summary(true, 2, null));
		expect(summarize({ mode: 'exclude', hosts: ['a.example'] })).toBe(messages.summary(false, 1, null));
		expect(messages.summary(true, 2, null)).not.toBe(messages.summary(false, 2, null));
	});

	test('summarize adds the followers once the list of their servers is read', () => {
		followerCounts.value = new Map([['a.example', 3], ['b.example', 4]]);
		try {
			// 一覧に無いサーバーは0人と数える。
			expect(summarize({ mode: 'include', hosts: ['a.example', 'b.example', 'z.example'] })).toBe(messages.summary(true, 3, 7));
			expect(messages.summary(true, 3, 7)).not.toBe(messages.summary(true, 3, null));
		} finally {
			followerCounts.value = null;
		}
	});

	test('describeTargets says that nothing is narrowed with no server, in either mode', () => {
		expect(describeTargets(null)).toBe(messages.footerAll);
		expect(describeTargets({ mode: 'exclude', hosts: [] })).toBe(messages.footerAll);
		expect(describeTargets({ mode: 'include', hosts: [] })).toBe(messages.footerAll);
	});

	test('describeTargets counts the servers and followers on two lines', () => {
		followerCounts.value = new Map([['a.example', 3], ['b.example', 4]]);
		try {
			expect(describeTargets({ mode: 'include', hosts: ['a.example', 'b.example'] })).toBe(messages.footer(true, 2, 7));
			expect(describeTargets({ mode: 'exclude', hosts: ['a.example'] })).toBe(messages.footer(false, 1, 3));
			expect(messages.footer(true, 2, 7).split('\n')).toHaveLength(2);
			expect(messages.footer(true, 2, 7)).not.toBe(messages.footer(false, 2, 7));
		} finally {
			followerCounts.value = null;
		}
	});

	test('the followers are left out when none are affected', () => {
		followerCounts.value = new Map([['a.example', 3]]);
		try {
			expect(describeTargets({ mode: 'exclude', hosts: ['z.example'] })).toBe(messages.footer(false, 1, 0));
			expect(messages.footer(false, 1, 0)).toBe(messages.footer(false, 1, null));
			expect(messages.footer(false, 1, 0)).not.toBe(messages.footer(false, 1, 3));
			expect(messages.summary(false, 1, 0)).toBe(messages.summary(false, 1, null));
		} finally {
			followerCounts.value = null;
		}
	});
});

describe('delivery-targets inheritance (#161)', () => {
	const answers: Record<string, unknown> = {
		mine: { restricted: true, own: true, mode: 'include', hosts: [{ host: 'a.example', name: 'A' }, { host: 'b.example', name: null }] },
		mineExclude: { restricted: true, own: true, mode: 'exclude', hosts: [{ host: 'b.example', name: null }] },
		mineEmpty: { restricted: true, own: true, inherited: { mode: 'include' } },
		mineChained: { restricted: true, own: true, mode: 'exclude', hosts: [{ host: 'z.example', name: null }], inherited: {} },
		others: { restricted: true },
		// モデレーターには他人の分の中身も返るが、フォームには出さない。
		moderated: { restricted: true, mode: 'include', hosts: [{ host: 'secret.example', name: null }] },
	};

	beforeEach(() => {
		_resetNoteTargetsForTest();
		followerCounts.value = null;
		initApi((async (_endpoint: string, params?: Record<string, unknown>) =>
			Object.fromEntries((params?.noteIds as string[]).filter(id => id in answers).map(id => [id, answers[id]]))) as never);
	});
	afterEach(() => _resetNoteTargetsForTest());

	const to = (replyId: string | null, quoteId: string | null = null) => ({ replyId, quoteId });
	async function loaded(context: { replyId: string | null; quoteId: string | null }) {
		inheritance(context);
		await Promise.all([context.replyId, context.quoteId].filter(id => id != null).map(id => noteTargets(id)));
		await Promise.resolve();
		return context;
	}

	test('combines conditions the way the backend does', () => {
		expect(combine({ mode: 'include', hosts: ['a', 'b'] }, { mode: 'include', hosts: ['b', 'c'] })).toEqual({ mode: 'include', hosts: ['b'] });
		expect(combine({ mode: 'include', hosts: ['a', 'b'] }, { mode: 'exclude', hosts: ['b'] })).toEqual({ mode: 'include', hosts: ['a'] });
		expect(combine({ mode: 'exclude', hosts: ['b'] }, { mode: 'include', hosts: ['a', 'b'] })).toEqual({ mode: 'include', hosts: ['a'] });
		expect(combine({ mode: 'exclude', hosts: ['a', 'b'] }, { mode: 'exclude', hosts: ['b', 'c'] })).toEqual({ mode: 'exclude', hosts: ['a', 'b', 'c'] });
	});

	test('the form line shows the servers only for one\'s own notes', async () => {
		expect(describeInheritance(to('mine'))).toBeNull();
		expect(describeInheritance(await loaded(to('mine')))).toBe(messages.inheritsDetail('reply', messages.summary(true, 2, null)));
		expect(describeInheritance(await loaded(to(null, 'mineExclude')))).toBe(messages.inheritsDetail('quote', messages.summary(false, 1, null)));
		expect(describeInheritance(await loaded(to('mine', 'mineExclude')))).toBe(messages.inheritsDetail('both', messages.summary(true, 1, null)));
		expect(describeInheritance(await loaded(to('mineEmpty')))).toBe(messages.inheritsDetail('reply', messages.nowhere));
		for (const id of ['others', 'moderated', 'mineChained']) {
			expect(describeInheritance(await loaded(to(id)))).toBe(messages.inherits('reply'));
		}
		expect(describeInheritance(await loaded(to('mine', 'others')))).toBe(messages.inherits('both'));
		expect(describeInheritance(await loaded(to('open')))).toBeNull();
	});

	test('the dialog counts one\'s own choice and adds that the inherited limit applies', async () => {
		const mine = await loaded(to('mine'));
		const own = { mode: 'exclude', hosts: ['a.example'] };
		expect(describeTargets(own, mine)).toBe(`${messages.footer(false, 1, null)}\n${messages.inheritsToo('reply')}`);
		expect(describeTargets(emptyOption(), mine)).toBe(describeInheritance(mine));
		// 組み合わせるとどこにも届かないことは、自分のノートへの返信でだけ出す。
		const none = { mode: 'include', hosts: ['z.example'] };
		expect(describeTargets(none, mine)).toBe(messages.nowhere);
		for (const id of ['others', 'moderated', 'mineChained']) {
			expect(describeTargets(none, await loaded(to(id)))).toBe(`${messages.footer(true, 1, null)}\n${messages.inheritsToo('reply')}`);
		}
		expect(describeTargets(emptyOption(), await loaded(to('mineEmpty')))).toBe(messages.nowhere);
		expect(describeTargets(emptyOption(), await loaded(to('open')))).toBe(messages.footerAll);
	});
});
