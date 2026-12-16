<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!--
	Xのコミュニティノート。fxtwitter-preview のカードと x-mirror のポストで同じものを使う (#145)。
	本体の折りたたみ (MkFolder) に入れ、本文と同じ部品でリンクを出す。「…」の
	「コミュニティノートを翻訳」で訳したものは、本体のノートと同じ翻訳の枠で下に出す。
-->
<template>
<MkFolder :defaultOpen="defaultOpen" data-fx-community-note @click.stop>
	<template #icon><i class="ti ti-users"></i></template>
	<template #label>コミュニティノート</template>
	<template #caption>読み手が追加した背景情報</template>
	<div class="_gaps_s">
		<FxRichText :text="note.text" :entities="note.entities" :textClass="$style.text"/>
		<MkTranslation :translating="translating ?? false" :translation="translation ?? null"/>
	</div>
</MkFolder>
</template>

<script lang="ts" setup>
import FxRichText from './FxRichText.vue';
import type { PublicTextEntity } from './api.js';
import { MkFolder, MkTranslation } from '@/plugin-api.js';

defineProps<{
	note: { text: string; entities?: PublicTextEntity[] };
	// 詳細では開いて出し、一覧やカードでは閉じて出す。
	defaultOpen?: boolean;
	translating?: boolean;
	translation?: { sourceLang: string; text: string } | null;
}>();
</script>

<style lang="scss" module>
.text {
	margin: 0;
	white-space: pre-wrap;
	overflow-wrap: anywhere;
}
</style>
