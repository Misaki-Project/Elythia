/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

import { onActivated, onDeactivated, onUnmounted, ref, watch } from 'vue';
import type { Ref } from 'vue';
import { getScrollContainer, scrollToTop } from '@@/js/scroll.js';
import { useDocumentVisibility } from '@@/js/use-document-visibility.js';

/**
 * What a plugin's timeline needs to add new items like the timelines of the
 * app do (#168): whether the reader is at the top, and whether the screen is
 * out of sight.
 *
 * rootEl is the element that starts at the top of the list. 一覧が空で要素が
 * 無いあいだは、先頭にいるものとして扱う。
 */
export function useTimelineScroll(rootEl: Readonly<Ref<HTMLElement | null>>, opts: {
	/** Called when the reader scrolls back to the top. */
	onTop: () => void;
}): {
	isTop: () => boolean;
	scrollToTop: () => void;
	/** The screen is hidden: the document is, or a `<KeepAlive>` keeps it in the background. */
	hidden: Readonly<Ref<boolean>>;
} {
	const visibility = useDocumentVisibility();
	const hidden = ref(visibility.value === 'hidden');
	let deactivated = false;
	let container: HTMLElement | null = null;

	const update = (): void => { hidden.value = deactivated || visibility.value === 'hidden'; };
	watch(visibility, update);
	onDeactivated(() => { deactivated = true; update(); });
	onActivated(() => { deactivated = false; update(); });

	function isTop(): boolean {
		if (container == null || rootEl.value == null || container.scrollTop <= 0) return true;
		// 決め方は MkStreamingNotesTimeline と同じ (一覧の頭が、容器の上端より上に隠れて
		// いなければ先頭)。offsetTop の基準は祖先の position や container-type で変わるので、
		// 置き場所を決められないプラグインの一覧では、画面の上の位置で比べる。
		return rootEl.value.getBoundingClientRect().top >= container.getBoundingClientRect().top - 1;
	}

	function onScroll(): void {
		// KeepAlive が DOM を切り離したときの scroll では、位置が 0 に見える。
		if (!hidden.value && isTop()) opts.onTop();
	}

	watch(rootEl, el => {
		if (el == null || container != null) return;
		container = getScrollContainer(el);
		container?.addEventListener('scroll', onScroll, { passive: true });
	}, { immediate: true, flush: 'post' });
	onUnmounted(() => container?.removeEventListener('scroll', onScroll));

	return {
		isTop,
		scrollToTop: () => { if (rootEl.value != null) scrollToTop(rootEl.value); },
		hidden,
	};
}
