/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

type Api = <T>(endpoint: string, params?: Record<string, unknown>) => Promise<T>;

let call: Api | null = null;

/** Called once from the plugin's setup. */
export function initApi(fn: Api): void {
	call = fn;
}

export type Author = { userId: string; username: string; host: string; notes: number };

export type Run = {
	startedAt: string;
	finishedAt: string | null;
	deleted: number;
	renotes: number;
	skipped: number;
	error: string;
	running: boolean;
};

export type Status = {
	countedAt: string | null;
	users: number;
	notes: number;
	latest: Run | null;
	prune: Run | null;
};

/** Up to how many users one page of the ranking has (バックエンドの pageSize)。 */
export const PAGE_SIZE = 50;

/** Calls one of this plugin's admin routes. */
export async function adminApi<T>(path: 'status' | 'ranking' | 'count', params: Record<string, unknown> = {}): Promise<T> {
	if (call == null) throw new Error('remote-notes: not initialized');
	return await call<T>(`plugin/remote-notes/admin/${path}`, params);
}

const format = new Intl.NumberFormat();

/** Formats a count with separators. */
export function count(n: number): string {
	return format.format(n);
}

/** Describes the last daily cleanup in one line. */
export function describePrune(run: Run | null): string {
	if (run == null) return 'まだ実行していません';
	const deleted = `${count(run.deleted)} 件のノートを削除${run.renotes > 0 ? `(ほかにリノート ${count(run.renotes)} 件)` : ''}`;
	if (run.finishedAt != null) return deleted;
	return `${run.running ? '実行中' : '途中で止まりました'}。ここまでに${deleted}`;
}
