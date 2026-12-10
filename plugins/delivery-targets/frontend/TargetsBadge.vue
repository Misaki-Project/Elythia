<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!--
配送先を絞ったノートのバッジ (#69)。ローカル限定のアイコンの隣に出る。
作者本人とモデレーター以上には、モードとサーバーをツールチップで出す。
それ以外の人には、絞っていることだけを出す (バックエンドが中身を返さない)。
-->
<template>
<span v-if="targets != null" :title="title" data-testid="delivery-targets-badge"><i class="ti ti-truck"></i></span>
</template>

<script lang="ts" setup>
import { computed, ref, watch } from 'vue';
import type { BadgeNote } from '@/plugin-api.js';
import { noteTargets } from './host.js';
import type { NoteTargets } from './host.js';
import { targetsTitle } from './badge.js';

const props = defineProps<{
	note: BadgeNote;
}>();

const targets = ref<NoteTargets | null>(null);

watch(() => props.note.id, (id) => {
	targets.value = null;
	// 指定はローカルのノートにしか無い。ローカル限定のノートは連合しない。
	if (props.note.userHost != null || props.note.localOnly) return;
	void noteTargets(id).then(v => {
		if (props.note.id === id) targets.value = v;
	});
}, { immediate: true });

const title = computed(() => targetsTitle(targets.value));
</script>

