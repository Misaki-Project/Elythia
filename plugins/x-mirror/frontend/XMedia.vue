<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<template>
<img v-if="url" :src="url" :alt="alt ?? ''" :class="$style.img" loading="lazy"/>
<div v-else :class="[$style.fallback, round ? $style.round : null]">
	<slot><i class="ti ti-photo"></i></slot>
</div>
</template>

<script lang="ts" setup>
import { onBeforeUnmount, ref, watch } from 'vue';
import { fetchMediaURL } from './api.js';

const props = defineProps<{ path?: string; alt?: string; round?: boolean }>();

const url = ref<string | null>(null);
let controller: AbortController | null = null;

function release(): void {
	controller?.abort();
	controller = null;
	if (url.value != null) URL.revokeObjectURL(url.value);
	url.value = null;
}

watch(() => props.path, async path => {
	release();
	if (path == null || path === '') return;
	const current = new AbortController();
	controller = current;
	const got = await fetchMediaURL(path, current.signal);
	if (controller === current) {
		url.value = got;
	} else if (got != null) {
		URL.revokeObjectURL(got);
	}
}, { immediate: true });

onBeforeUnmount(release);
</script>

<style lang="scss" module>
.img {
	display: block;
	width: 100%;
	height: 100%;
	object-fit: cover;
}

.fallback {
	display: flex;
	align-items: center;
	justify-content: center;
	width: 100%;
	height: 100%;
	background: var(--MI_THEME-buttonBg);
	color: var(--MI_THEME-fgTransparentWeak);
	font-weight: bold;
}

.round {
	border-radius: 999px;
}
</style>
