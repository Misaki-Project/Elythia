<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<template>
<XColumn :menu="menu" :column="column" :isStacked="isStacked" :refresher="refresh">
	<template #header>
		<i :class="timeline?.icon ?? 'ti ti-plug'"></i><span style="margin-left: 8px;">{{ column.name || contentTitle || timeline?.title || column.timelineNameCache }}</span>
	</template>

	<component
		:is="timeline.component"
		v-if="timeline"
		ref="pluginTimeline"
		:key="column.pluginTimeline + JSON.stringify(settings)"
		:settings="settings"
		:inDeck="true"
		@title="contentTitle = $event"
	/>
</XColumn>
</template>

<script lang="ts" setup>
import { computed, onMounted, ref } from 'vue';
import XColumn from './column.vue';
import type { Column } from '@/deck.js';
import type { MenuItem } from '@/types/menu.js';
import { updateColumn } from '@/deck.js';
import * as os from '@/os.js';
import { $i } from '@/i.js';
import { availableBasicTimelines } from '@/timelines.js';
import { resolvePluginTimeline, timelineSettingOptions, timelineSettings } from '@/plugin-api.js';
import { serverPlugins } from '@/server-plugins.generated.js';

const props = defineProps<{
	column: Column;
	isStacked: boolean;
}>();

const timeline = computed(() => resolvePluginTimeline(serverPlugins, $i, props.column.pluginTimeline ?? ''));
const settings = computed(() => (timeline.value ? timelineSettings(timeline.value, props.column.pluginSettings) : {}));
const pluginTimeline = ref<{ reloadTimeline?: () => void | Promise<void> } | null>(null);
// 中身が知らせた見出し (選んだアカウントなど)。カラムの名前があればそちらを使う。
const contentTitle = ref<string | null>(null);

async function refresh(): Promise<void> {
	await pluginTimeline.value?.reloadTimeline?.();
}

// 無効にされたか消えたプラグインのカラムは、基本のタイムラインのカラムに戻す (#75)。
// 消すと並びが崩れるので、場所はそのままにする。
onMounted(() => {
	if (timeline.value != null) return;
	updateColumn(props.column.id, {
		type: 'tl',
		tl: availableBasicTimelines()[0],
		pluginTimeline: undefined,
		pluginSettings: undefined,
		timelineNameCache: undefined,
	});
});

const menu = computed<MenuItem[]>(() => (timeline.value?.settings ?? []).map(setting => ({
	icon: 'ti ti-adjustments',
	text: setting.label,
	action: async () => {
		const options = await timelineSettingOptions(setting);
		const { canceled, result } = await os.select({
			title: setting.label,
			items: options.map(o => ({ value: o.value, label: o.label })),
			default: settings.value[setting.key],
		});
		if (canceled || result == null) return;
		updateColumn(props.column.id, { pluginSettings: { ...settings.value, [setting.key]: result } });
	},
})));
</script>
