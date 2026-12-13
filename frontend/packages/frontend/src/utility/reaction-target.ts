/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import type * as Elythia from 'elythia-js';

/**
 * Where the reaction chips send reactions, when the target is not a note.
 *
 * プラグインが、ノートではないもの (x-mirror の X のポストなど) に本体の
 * リアクションの部品 (`MkReactionsViewer`) を使うための差し替え口 (#92)。
 * `DI.reactionTarget` で provide すると、チップはノートの API の代わりにこれを呼ぶ。
 * 表示する数と自分のリアクションは、呼び出し側が props で渡し直す。
 */
export type ReactionTarget = {
	create(reaction: string): Promise<void>;
	delete(): Promise<void>;
	/** Users who reacted with the reaction, for the chip's tooltip. */
	users(reaction: string): Promise<Elythia.entities.UserLite[]>;
};
