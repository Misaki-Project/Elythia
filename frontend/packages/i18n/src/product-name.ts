/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import type { ILocale } from './types.js';

/** The name this fork shows on the screen. backend の config.DisplayName と揃える。 */
export const PRODUCT_NAME = 'Vereffenia';

/** Where the source of this fork is. */
export const PRODUCT_REPOSITORY_URL = 'https://github.com/Misaki-Project/Elythia';

/** 元になった Elythia そのものを指す語。ここは書き換えない。 */
const KEEP = new Set(['_aboutMkGo.sourceCodeOfMkGo', '_aboutMkGo.elythiaNetworkDescription']);

/**
 * Replaces the name of the upstream software with PRODUCT_NAME in every word.
 * The locale is modified in place and returned.
 *
 * 語のファイル (locales-elythia) は Elythia のまま持ち、読むときに書き換える。ファイルを直接
 * 直すと、20ほどの言語のファイルが、Elythia を取り込むたびに衝突する。
 */
export function renameProduct<T extends ILocale>(locale: T, prefix = ''): T {
	const target: ILocale = locale;
	for (const [key, value] of Object.entries(target) as [string, unknown][]) {
		const path = prefix + key;
		if (typeof value === 'string') {
			if (!KEEP.has(path)) target[key] = renameIn(value);
		} else if (typeof value === 'object' && value !== null) {
			renameProduct(value as ILocale, `${path}.`);
		}
	}
	return locale;
}

function renameIn(text: string): string {
	return text
		.replace(/https:\/\/github\.com\/Elythia-Network\/elythia\b/g, PRODUCT_REPOSITORY_URL)
		// 母音で始まる名前に合わせた冠詞と前置詞 (英語の an、フランス語などの d')
		.replace(/\b([Aa])n (?=["“]?Elythia)/g, '$1 ')
		.replace(/\b([Dd])['’](?=Elythia)/g, '$1e ')
		// URL の中は書き換えない
		.replace(/(?<!\/)Elythia/g, PRODUCT_NAME);
}
