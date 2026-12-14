<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!--
本体のノート (MkNote) の翻訳と同じ見た目で、翻訳中と翻訳の結果を出す。
プラグインが本体の翻訳器で訳した本文を出すために使う (plugin-api の MkTranslation)。
-->
<template>
<div v-if="translating || translation" :class="$style.root">
	<MkLoading v-if="translating" mini/>
	<div v-else-if="translation">
		<b>{{ i18n.tsx.translatedFrom({ x: translation.sourceLang }) }}: </b>
		<span :class="$style.text" class="_selectable">{{ translation.text }}</span>
	</div>
</div>
</template>

<script lang="ts" setup>
import { i18n } from '@/i18n.js';

defineProps<{
	translating: boolean;
	translation: { sourceLang: string; text: string } | null;
}>();
</script>

<style lang="scss" module>
.root {
	border: solid 0.5px var(--MI_THEME-divider);
	border-radius: var(--MI-radius);
	padding: 12px;
	margin-top: 8px;
}

.text {
	white-space: pre-wrap;
	overflow-wrap: break-word;
}
</style>
