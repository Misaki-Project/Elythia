/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { afterEach, expect, test } from 'vitest';
import { cleanup, render, waitFor } from '@testing-library/vue';
import FxRichText from './FxRichText.vue';
import type { PublicTextEntity } from './api.js';
import { components } from '@/components/index.js';
import { directives } from '@/directives/index.js';

const globals = { components, directives };

afterEach(() => cleanup());

function view(props: { text: string; entities?: PublicTextEntity[]; truncate?: boolean; moreTo?: string | null }) {
	return render(FxRichText, { props, global: globals });
}

// ハッシュタグは X ではなく Elythia のハッシュタグへつなぐ (#91)。
test('hashtags link to the Elythia hashtag page', async () => {
	const v = view({ text: 'a #無限大ANANTA b', entities: [{ kind: 'hashtag', start: 2, end: 12, display: '#無限大ANANTA', tag: '無限大ANANTA' }] });
	const link = await v.findByText('#無限大ANANTA');
	expect(link.closest('a')?.getAttribute('href')).toBe(`/tags/${encodeURIComponent('無限大ANANTA')}`);
	expect(link.closest('a')?.hasAttribute('data-fx-hashtag')).toBe(true);
	expect(v.container.textContent).toBe('a #無限大ANANTA b');
});

test('mentions and urls keep their links, other text stays plain', async () => {
	const v = view({
		text: '@alice https://e.example/a',
		entities: [
			{ kind: 'mention', start: 0, end: 6, display: '@alice', href: 'https://x.com/alice' },
			{ kind: 'url', start: 7, end: 26, display: 'https://e.example/a', href: 'https://e.example/a' },
		],
	});
	expect(v.container.querySelector('a[href="https://x.com/alice"]')).toBeTruthy();
	// MkUrl は非同期に読まれる。
	await waitFor(() => expect(v.container.querySelector('a[href="https://e.example/a"]')).toBeTruthy());
});

// 省略は fxtwitter-preview のカードと同じ条件 (5行か140字) で、「もっと見る」は moreTo へ移る。
test('long text is truncated and links to moreTo', () => {
	const text = Array.from({ length: 7 }, (_, i) => `line${i}`).join('\n');
	const v = view({ text, truncate: true, moreTo: '/plugin/x-mirror/post/1001' });
	expect(v.container.textContent).toContain('line4');
	expect(v.container.textContent).not.toContain('line5');
	expect(v.container.querySelector('[data-fx-more]')?.getAttribute('href')).toBe('/plugin/x-mirror/post/1001');
});

test('text is not truncated without truncate, and no more link without moreTo', () => {
	const text = Array.from({ length: 7 }, (_, i) => `line${i}`).join('\n');
	expect(view({ text }).container.textContent).toContain('line6');
	const v = view({ text, truncate: true, moreTo: null });
	expect(v.container.textContent).not.toContain('line6');
	expect(v.container.querySelector('[data-fx-more]')).toBeNull();
});

test('short text has no ellipsis or more link', () => {
	const v = view({ text: 'short', truncate: true, moreTo: '/x' });
	expect(v.container.textContent).toBe('short');
	expect(v.container.querySelector('[data-fx-more]')).toBeNull();
});
