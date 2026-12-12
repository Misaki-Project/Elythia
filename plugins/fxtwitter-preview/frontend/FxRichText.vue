<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!--
	Xのポストの本文。fxtwitter-preview のカードと x-mirror のポストで同じものを使う (#91)。
	リンクはサーバーが組み立てた textEntities だけから作り、本文の文字列からは作らない。
	ハッシュタグは X ではなく Elythia のハッシュタグへつなぐ。
-->
<template>
<p :class="textClass"><template v-for="segment in segments" :key="segment.key"><MkUrl v-if="segment.kind === 'url' && segment.href" :url="segment.href" :aria-label="segment.text" @click.stop/><MkA v-else-if="segment.kind === 'hashtag' && segment.href" class="_link" :to="segment.href" data-fx-hashtag @click.stop>{{ segment.text }}</MkA><MkA v-else-if="segment.kind === 'mention' && mentionPath(segment.text)" class="_link" :to="mentionPath(segment.text)!" data-fx-mention @click.stop>{{ segment.text }}</MkA><a v-else-if="segment.kind === 'mention' && segment.href" class="_link" :href="segment.href" target="_blank" rel="nofollow noopener noreferrer" @click.stop>{{ segment.text }}</a><span v-else>{{ segment.text }}</span></template><span v-if="summary.truncated">…</span></p>
<MkA v-if="summary.truncated && moreTo" :class="moreClass" :to="moreTo" data-fx-more @click.stop>もっと見る</MkA>
</template>

<script lang="ts" setup>
import { computed } from 'vue';
import { truncatePostText } from './api.js';
import type { PublicTextEntity } from './api.js';
import { MkA, MkUrl } from '@/plugin-api.js';

const props = defineProps<{
	text: string;
	entities?: PublicTextEntity[];
	// 省略するか。省略は truncatePostText (5行か140字) に従い、「もっと見る」は moreTo へ移る。
	truncate?: boolean;
	moreTo?: string | null;
	textClass?: string;
	moreClass?: string;
	// メンションの移動先 (x-mirror のプロフィールなど。#96)。null を返すと今までどおり X へのリンク。
	mentionTo?: (handle: string) => string | null;
}>();

function mentionPath(text: string): string | null {
	const handle = text.replace(/^[@＠]/, '');
	return props.mentionTo != null && /^[A-Za-z0-9_]{1,15}$/.test(handle) ? props.mentionTo(handle) : null;
}

type TextSegment = { key: string; kind?: PublicTextEntity['kind']; text: string; href?: string };

const summary = computed(() => props.truncate ? truncatePostText(props.text) : { text: props.text, truncated: false });
const segments = computed(() => richTextSegments(summary.value.text, props.entities ?? []));

function richTextSegments(text: string, entities: PublicTextEntity[]): TextSegment[] {
	const segments: TextSegment[] = [];
	let cursor = 0;
	for (const entity of entities) {
		if (entity.start < cursor || entity.end > text.length || entity.end <= entity.start) continue;
		if (entity.start > cursor) segments.push({ key: `text:${cursor}`, text: text.slice(cursor, entity.start) });
		if (entity.kind === 'hashtag' && entity.tag != null) {
			segments.push({ key: `tag:${entity.start}`, kind: 'hashtag', text: entity.display, href: `/tags/${encodeURIComponent(entity.tag)}` });
		} else if (entity.href != null) {
			segments.push({ key: `${entity.kind}:${entity.start}`, kind: entity.kind, text: entity.display, href: entity.href });
		} else {
			segments.push({ key: `text:${entity.start}`, text: text.slice(entity.start, entity.end) });
		}
		cursor = entity.end;
	}
	if (cursor < text.length) segments.push({ key: `text:${cursor}`, text: text.slice(cursor) });
	return segments.length > 0 ? segments : [{ key: 'text:0', text }];
}
</script>
