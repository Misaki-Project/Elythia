/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import type { PluginChartSeries, PluginChartUnit } from '@/plugin-api.js';

// 取得の記録のページ (#138) の、値の意味と言葉。

export type FetchSource = 'fxtwitter' | 'xapi';
export type FetchRange = '3h' | '24h' | '7d' | '30d';
export type FetchCounts = { times: string[]; sources: Partial<Record<FetchSource, { requests: number[]; errors: number[] }>> };
export type FetchError = { id: number; at: string; source: FetchSource; kind: string; target: string; class: string; detail: string };

export const rangeItems: { value: FetchRange; label: string; unit: PluginChartUnit }[] = [
	{ value: '3h', label: '直近3時間(5分ごと)', unit: 'minute' },
	{ value: '24h', label: '直近24時間(1時間ごと)', unit: 'hour' },
	{ value: '7d', label: '直近7日(1時間ごと)', unit: 'day' },
	{ value: '30d', label: '直近30日(1日ごと)', unit: 'day' },
];

export const sourceLabels: Record<FetchSource, string> = { fxtwitter: 'FxTwitter', xapi: 'X API' };

/** One series for each source, 順番と色が期間で変わらないよう、記録の無い取得先も0で出す。 */
export function sourceSeries(counts: FetchCounts, key: 'requests' | 'errors'): PluginChartSeries[] {
	return (Object.keys(sourceLabels) as FetchSource[]).map(source => ({
		label: sourceLabels[source],
		data: counts.sources[source]?.[key] ?? counts.times.map(() => 0),
	}));
}

const kindLabels: Record<string, string> = {
	feed: '新しいポストの確認',
	post: 'ポスト',
	replies: '返信の一覧',
	profile: 'プロフィール',
	timeline: 'アカウントの一覧',
};

const classLabels: Record<string, string> = {
	not_found: '見つからない(404)',
	upstream_429: '回数の制限(429)',
	upstream_5xx: '取得先の障害(5xx)',
	upstream_status: '想定外の応答(ステータス)',
	network: '接続できない・時間切れ',
	read: '応答を最後まで読めない',
	content_type: '想定外の応答(種類)',
	response_too_large: '応答が大きすぎる',
	schema: '想定外の応答(形)',
	x_api_429: '回数の制限(429)',
	x_api_auth: '認証か契約の失敗',
	x_api_unavailable: 'X APIを使えない',
};

// 知らない種類は、そのまま出す。
export function kindLabel(kind: string): string {
	return kindLabels[kind] ?? kind;
}

export function classLabel(c: string): string {
	return classLabels[c] ?? c;
}
