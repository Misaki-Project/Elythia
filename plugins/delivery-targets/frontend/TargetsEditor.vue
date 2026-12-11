<!--
SPDX-FileCopyrightText: Elythia-Network
SPDX-License-Identifier: AGPL-3.0-only
-->

<!--
配送先の指定 (#69)。投稿フォームのボタンから開くダイアログの中に置かれる。
見た目は CherryPick の「配送先制御」に寄せ、フォロワーのいるサーバーをチェックで
選ぶ。ダイアログの大きさは変えず、上の操作を詰めて、一覧だけをスクロールさせる。
-->
<template>
<div :class="$style.root">
	<template v-if="showPresets">
		<div :class="$style.row" data-testid="delivery-targets-presets">
			<MkSelect v-model="presetId" :items="presetItems" small :class="$style.grow" data-testid="delivery-targets-preset">
				<template #prefix><i class="ti ti-bookmarks"></i></template>
			</MkSelect>
			<button class="_button" :class="$style.iconButton" :disabled="!canSave" :title="messages.presetSave" :aria-label="messages.presetSave" data-testid="delivery-targets-preset-save" @click="startSave()"><i class="ti ti-device-floppy"></i></button>
			<button class="_button" :class="[$style.iconButton, $style.danger]" :disabled="selectedPreset == null" :title="messages.presetDelete" :aria-label="messages.presetDelete" data-testid="delivery-targets-preset-delete" @click="removePreset()"><i class="ti ti-trash"></i></button>
		</div>
		<div v-if="saving" :class="$style.row">
			<MkInput v-model="presetName" type="text" small :placeholder="messages.presetName" :class="$style.grow" data-testid="delivery-targets-preset-name" @enter="confirmSave()"/>
			<button class="_button" :class="[$style.iconButton, $style.accent]" :disabled="presetName.trim() === ''" :title="messages.presetSaveConfirm" :aria-label="messages.presetSaveConfirm" data-testid="delivery-targets-preset-confirm" @click="confirmSave()"><i class="ti ti-check"></i></button>
			<button class="_button" :class="$style.iconButton" :title="messages.presetCancel" :aria-label="messages.presetCancel" @click="saving = false"><i class="ti ti-x"></i></button>
		</div>
		<div v-if="presets != null" :class="$style.caption" data-testid="delivery-targets-preset-count">
			{{ messages.presetCountLabel }}<span :class="{ [$style.countOver]: atLimit }" data-testid="delivery-targets-preset-count-value">{{ presets.presets.length }}</span> / {{ messages.presetCountUnit(presets.limit) }}
		</div>
		<div v-if="overLimit" :class="$style.error" data-testid="delivery-targets-preset-over-limit">{{ messages.presetOverLimitWarning }}</div>
	</template>
	<div v-if="presetMessage != null" :class="$style.error" data-testid="delivery-targets-preset-message">{{ presetMessage }}</div>

	<div :class="$style.row">
		<MkSelect v-model="mode" :items="modeItems" small :class="$style.grow" data-testid="delivery-targets-mode">
			<template #prefix><i class="ti ti-truck-delivery"></i></template>
		</MkSelect>
		<span :class="$style.info" :title="modeHelp"><i class="ti ti-info-circle"></i></span>
	</div>

	<div :class="$style.listArea">
		<MkInput v-model="query" type="search" small :placeholder="messages.search" data-testid="delivery-targets-search">
			<template #prefix><i class="ti ti-search"></i></template>
		</MkInput>
		<label :class="$style.expand">
			<input v-model="expand" type="checkbox" :class="$style.check" data-testid="delivery-targets-expand">
			<span>{{ messages.expandSearch }}</span>
		</label>
		<div :class="$style.servers" data-testid="delivery-targets-servers">
			<MkLoading v-if="followers === undefined"/>
			<template v-else>
				<label v-for="row in visibleRows" :key="row.host" :class="$style.server" data-testid="delivery-targets-server">
					<input type="checkbox" :class="$style.check" :checked="option.hosts.includes(row.host)" @change="toggle(row.host, ($event.target as HTMLInputElement).checked)">
					<span :class="$style.serverInfo">
						<span :class="$style.serverHost">{{ row.name != null ? `${row.name} (${row.host})` : row.host }}</span>
						<!-- 行の高さをそろえるため、フォロワーのいないサーバーにも2行目を出す。 -->
						<span :class="$style.serverCount">{{ row.count != null ? messages.followerCount(row.count) : messages.noFollowers }}</span>
					</span>
				</label>
				<div v-if="visibleRows.length === 0" :class="[$style.caption, $style.center]">{{ emptyText }}</div>
			</template>
		</div>
		<div v-if="footText != null" :class="[$style.caption, $style.center]">{{ footText }}</div>
	</div>
</div>
</template>

<script lang="ts" setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue';
import { MkInput, MkLoading, MkSelect } from '@/plugin-api.js';
import { messages } from './messages.js';
import { setHost, toOption } from './option.js';
import type { DeliveryTargetsOption } from './option.js';
import { deletePreset, followerHosts, listPresets, savePreset, searchServers } from './host.js';
import type { FollowerHosts, PresetList } from './host.js';
import { serverRows, withFound } from './rows.js';

const props = defineProps<{
	modelValue: unknown;
}>();

const emit = defineEmits<{
	(ev: 'update:modelValue', value: DeliveryTargetsOption): void;
}>();

const option = computed(() => toOption(props.modelValue));

function update(next: DeliveryTargetsOption) {
	emit('update:modelValue', next);
}

const modeItems: { value: DeliveryTargetsOption['mode']; label: string }[] = [
	{ value: 'include', label: messages.include },
	{ value: 'exclude', label: messages.exclude },
];

const mode = computed<DeliveryTargetsOption['mode']>({
	get: () => option.value.mode,
	set: (v) => update({ ...option.value, mode: v }),
});

const modeHelp = computed(() => [
	option.value.mode === 'include' ? messages.includeCaption : messages.excludeCaption,
	messages.followerHostsCaption,
	messages.noteCaption,
].join('\n'));

function toggle(host: string, selected: boolean) {
	update(setHost(option.value, host, selected));
}

// フォロワーのいるサーバーの一覧。undefined は読み込み中、null は読めなかった。
const followers = ref<FollowerHosts | null | undefined>(undefined);
const followersController = new AbortController();
void followerHosts(followersController.signal).then(v => {
	followers.value = v;
});

// 一覧は、選んだもの (フォロワーの一覧に無いもの) → フォロワーのいるサーバー →
// 広げた検索で見つかったもの、の順。選んだものは、広げた検索をやめても残り、
// チェックを外すと消える。
const query = ref('');
const expand = ref(false);
const found = ref<{ host: string; name: string | null }[]>([]);
// 広げた検索で見つけたサーバーの名前。検索をやめた後も、選んだ行に名前を出す。
const foundNames = ref(new Map<string, string | null>());
const rows = computed(() => serverRows(followers.value?.hosts ?? [], option.value.hosts, '', foundNames.value));
const visibleRows = computed(() => {
	const base = serverRows(followers.value?.hosts ?? [], option.value.hosts, query.value, foundNames.value);
	return expand.value ? withFound(base, found.value, query.value) : base;
});

const emptyText = computed(() => {
	if (followers.value === null) return messages.followerHostsFailed;
	if (query.value.trim() !== '') return expand.value ? messages.searchEmpty : messages.searchEmptyExpand;
	return messages.followerHostsEmpty;
});

const footText = computed(() => {
	if (followers.value?.truncated) return messages.followerHostsTruncated;
	if (query.value.trim() !== '' && !expand.value && rows.value.length > 0) return messages.searchResults(visibleRows.value.length, rows.value.length);
	return null;
});

// 広げた検索は、入力が止まってから引く。打つたびに API を呼ばない。
let timer: number | null = null;
let controller: AbortController | null = null;
watch([query, expand], ([q, on]) => {
	if (timer != null) window.clearTimeout(timer);
	controller?.abort();
	if (!on || q.trim() === '') {
		found.value = [];
		return;
	}
	timer = window.setTimeout(async () => {
		controller = new AbortController();
		found.value = await searchServers(q, controller.signal);
		const names = new Map(foundNames.value);
		for (const f of found.value) names.set(f.host, f.name);
		foundNames.value = names;
	}, 300);
});

// プリセット。undefined は読み込み中、null は読めなかった。
const presets = ref<PresetList | null | undefined>(undefined);
const presetId = ref('');
const saving = ref(false);
const presetName = ref('');
const presetMessage = ref<string | null>(null);
const presetsController = new AbortController();
void listPresets(presetsController.signal).then(v => {
	presets.value = v;
	if (v == null) presetMessage.value = messages.presetsFailed;
});

// 上限に達したら保存のボタンを止める。上限が後から下がって超えているときは、
// 新しいものが選べないことも知らせる。
// ポリシーの上限が0なら、プリセットは使えないので、欄ごと出さない。読み込み中も
// 出さない (上限が分かる前に出して消すと、画面が跳ねる)。
const showPresets = computed(() => presets.value != null && presets.value.limit > 0);
const atLimit = computed(() => presets.value != null && presets.value.presets.length >= presets.value.limit);
const overLimit = computed(() => presets.value != null && presets.value.presets.length > presets.value.limit);

const selectedPreset = computed(() => presets.value?.presets.find(p => p.id === presetId.value) ?? null);

// 上限に達していても、選んだプリセットの上書きはできる (件数が増えないため)。
const canSave = computed(() => !atLimit.value || selectedPreset.value != null);

const presetItems = computed(() => {
	const list = presets.value?.presets ?? [];
	const items: ({ value: string; label: string } | { type: 'group'; label: string; items: { value: string; label: string }[] })[] = [
		{ value: '', label: messages.presetNone },
		...list.filter(p => p.selectable).map(p => ({ value: p.id, label: p.name })),
	];
	const over = list.filter(p => !p.selectable);
	if (over.length > 0) {
		items.push({ type: 'group', label: messages.presetOverLimit, items: over.map(p => ({ value: p.id, label: p.name })) });
	}
	return items;
});

// 選んだプリセットの配送先を入れる。上限を超えたものは、選べても (削除のため)
// 配送先には入れない。
watch(presetId, () => {
	presetMessage.value = null;
	const p = selectedPreset.value;
	if (p == null || !p.selectable) return;
	update({ mode: p.mode, hosts: [...p.hosts] });
});

function startSave() {
	if (!canSave.value) return;
	presetMessage.value = null;
	presetName.value = selectedPreset.value?.name ?? '';
	saving.value = true;
}

async function confirmSave() {
	const name = presetName.value.trim();
	if (name === '') return;
	if (option.value.hosts.length === 0) {
		presetMessage.value = messages.presetSaveNeedsHosts;
		return;
	}
	const res = await savePreset(name, option.value.mode, option.value.hosts);
	if (!res.ok) {
		presetMessage.value = res.reason === 'limit' ? messages.presetLimit(presets.value?.limit ?? 0) : messages.presetFailed;
		return;
	}
	presets.value = res.list;
	saving.value = false;
	presetMessage.value = null;
	presetId.value = res.list.presets.find(p => p.name === name)?.id ?? '';
}

async function removePreset() {
	const p = selectedPreset.value;
	if (p == null) return;
	if (!await deletePreset(p.id)) {
		presetMessage.value = messages.presetDeleteFailed;
		return;
	}
	presetId.value = '';
	presets.value = await listPresets() ?? presets.value;
}

onBeforeUnmount(() => {
	if (timer != null) window.clearTimeout(timer);
	controller?.abort();
	followersController.abort();
	presetsController.abort();
});
</script>

<style lang="scss" module>
// ダイアログ (450x500) の中で、上の操作とホストの「クリア」を引いた残りを一覧に
// 充てる。ダイアログ全体はスクロールさせず、一覧だけをスクロールさせる。
.root {
	display: flex;
	flex-direction: column;
	gap: 10px;
	height: 362px;

	@media (max-width: 500px) {
		// 狭い画面ではダイアログが下から全高で出るので、一覧も高くする。
		height: calc(100dvh - 200px);
	}
}

.row {
	display: flex;
	align-items: center;
	gap: 6px;
}

.grow {
	flex: 1;
	min-width: 0;
}

.iconButton {
	flex-shrink: 0;
	width: 33px;
	height: 33px;
	border-radius: 8px;
	background: var(--MI_THEME-buttonBg);

	&:hover:not(:disabled) {
		background: var(--MI_THEME-buttonHoverBg);
	}

	&:disabled {
		opacity: 0.5;
		cursor: default;
	}
}

.danger {
	color: var(--MI_THEME-error);
}

.accent {
	color: var(--MI_THEME-accent);
}

.info {
	flex-shrink: 0;
	padding: 0 4px;
	opacity: 0.7;
	cursor: help;
}

.caption {
	font-size: 0.85em;
	opacity: 0.7;
}

.center {
	text-align: center;
}

.error {
	font-size: 0.85em;
	color: var(--MI_THEME-error);
}

.countOver {
	font-weight: bold;
	color: var(--MI_THEME-error);
}

.listArea {
	display: flex;
	flex-direction: column;
	gap: 6px;
	flex: 1;
	min-height: 0;
	margin-top: auto;
}

.expand {
	display: flex;
	align-items: center;
	gap: 8px;
	font-size: 0.85em;
	cursor: pointer;
	user-select: none;
}

.servers {
	flex: 1;
	min-height: 120px;
	overflow-y: auto;
	display: flex;
	flex-direction: column;
	gap: 2px;
	padding: 6px;
	border: 1px solid var(--MI_THEME-divider);
	border-radius: 6px;
	background: var(--MI_THEME-bg);
}

.server {
	display: flex;
	align-items: flex-start;
	gap: 10px;
	padding: 6px 8px;
	border-radius: 6px;
	cursor: pointer;

	&:hover {
		background: var(--MI_THEME-buttonHoverBg);
	}
}

.check {
	flex-shrink: 0;
	width: 16px;
	height: 16px;
	margin: 2px 0 0 0;
	accent-color: var(--MI_THEME-accent);
	cursor: pointer;
}

.serverInfo {
	display: flex;
	flex-direction: column;
	flex: 1;
	min-width: 0;
}

.serverHost {
	font-weight: 500;
	color: var(--MI_THEME-fg);
	word-break: break-all;
	line-height: 1.3;
}

.serverCount {
	font-size: 0.8em;
	opacity: 0.7;
	margin-top: 2px;
	line-height: 1.2;
}
</style>
