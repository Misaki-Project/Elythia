<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!--
YouTube の動画を前面に出して再生する (#89)。外を押すか Esc で閉じ、閉じたら
プレイヤーごと外すので再生も止まる。本体の MkYouTubePlayer はウィンドウで出すが、
こちらはノートの中の動画を押したときに、その場で前面に重ねて見るためのもの。
-->
<template>
<MkModal ref="modal" :zPriority="'middle'" :preferType="'dialog'" @click="close" @closed="emit('closed')" @esc="close">
	<div :class="$style.root" data-testid="youtube-modal">
		<iframe
			v-if="src != null"
			:class="$style.player"
			:src="src"
			:title="title ?? 'YouTube'"
			allow="autoplay; encrypted-media; picture-in-picture; fullscreen"
			allowfullscreen
			referrerpolicy="strict-origin-when-cross-origin"
		></iframe>
	</div>
</MkModal>
</template>

<script lang="ts" setup>
import { computed, useTemplateRef } from 'vue';
import MkModal from '@/components/MkModal.vue';
import { youTubeEmbedUrl } from '@/utility/youtube-embed.js';

const props = defineProps<{
	videoId: string;
	title?: string;
}>();

const emit = defineEmits<{
	(ev: 'closed'): void;
}>();

const modal = useTemplateRef('modal');
const src = computed(() => youTubeEmbedUrl(props.videoId));

function close(): void {
	modal.value?.close();
}
</script>

<style lang="scss" module>
.root {
	width: min(960px, calc(100vw - 32px));
	aspect-ratio: 16 / 9;
	max-height: calc(100dvh - 32px);
	overflow: clip;
	border-radius: var(--MI-radius);
	background: #000;
}

.player {
	display: block;
	width: 100%;
	height: 100%;
	border: none;
}
</style>
