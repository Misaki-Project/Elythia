/*
 * SPDX-FileCopyrightText: syuilo and misskey-project
 * SPDX-License-Identifier: AGPL-3.0-only
 */
import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@testing-library/vue';
import { defineComponent, nextTick, ref } from 'vue';
import { preferReactive, preferState } from '../../../frontend/packages/frontend/test/setup.unit.js';
import AdminPage from './AdminPage.vue';
import FxVideoPreview from './FxVideoPreview.vue';
import plugin, { FxPreview, initApi, loadPreview, provider, statusID } from './index.js';
import type { PreviewResponse, PublicPost } from './api.js';
import type { PluginHost, PreviewContext, PreviewInput, PreviewProvider } from '@/plugin-api.js';
import { components } from '@/components/index.js';
import { directives } from '@/directives/index.js';
import MkPluginUrlPreview from '@/components/MkPluginUrlPreview.vue';
import MkCwButton from '@/components/MkCwButton.vue';
import { _resetPreviewsForTest, launchServerPlugins } from '@/plugin-api.js';

vi.mock('@/server-plugins.generated.js', () => ({ serverPlugins: [] }));
const youTube = vi.hoisted(() => ({ open: vi.fn(async (_videoId: string) => true) }));
vi.mock('@/plugin-api.js', async importOriginal => ({ ...await importOriginal<typeof import('@/plugin-api.js')>(), openYouTubePlayer: (videoId: string) => youTube.open(videoId) }));
const input = { kind: 'url', href: 'https://x.com/alice/status/1234567890' } satisfies PreviewInput;
const context: PreviewContext = { detail: true, revealed: true, active: true, inViewport: true, source: { kind: 'note', noteId: 'note-1' } };
const globals = { components, directives };
let api: ReturnType<typeof vi.fn>;
let media: ReturnType<typeof vi.fn>;
let viewer = vi.fn<PluginHost['openMedia']>();
let intersect: (visible: boolean) => void;
let publicImageResponse: () => Response | Promise<Response>;
let publicVideoResponse: () => Response | Promise<Response>;
const videoURL = '/api/plugin/fxtwitter-preview/media/video/1234567890/main/0?noteId=note-1&token=opaque-token';
const quoteVideoURL = '/api/plugin/fxtwitter-preview/media/video/1234567890/quote/0?noteId=note-1&token=opaque-token';
const videoDescriptor = (playbackUrl = videoURL, mediaIdentity = 'x-video-main') => ({ provider: 'x' as const, mediaIdentity, playbackAvailable: true, playbackUrl, durationMs: 65_000 });

function data(): PreviewResponse & { post: PublicPost } {
	return { state: 'ready', post: { id: '1234567890', url: input.href, text: 'public body', author: { name: 'Alice', screenName: 'alice' }, likes: 1, reposts: 2, quotes: 3, replies: 4, images: [], hasVideo: true, videos: [videoDescriptor()] } };
}

function fixtureHost(me: PluginHost['me'] = { id: 'u1', username: 'u1', host: null }): PluginHost {
	// The public PluginHost contract names this authenticated resource method fetch.
	// eslint-disable-next-line id-denylist
	return { name: 'fxtwitter-preview', me, api: api as PluginHost['api'], fetch: media as PluginHost['fetch'], openMedia: viewer, shouldHideSensitiveMedia: isSensitive => isSensitive, canRevealSensitiveMedia: async () => true, slot() {}, preview: { register() {} }, postForm: { registerPasteTransform() {}, registerNoteOption() {} }, note: { registerHeaderBadge() {} }, events: { on: () => () => {}, available: false } };
}

async function register() {
	await plugin.setup({ ...fixtureHost(), preview: { register(value) { providerToRegister = value; } } });
	await launchServerPlugins([{ name: 'fx-test', setup(host) { host.preview.register(must(providerToRegister)); } }]);
}

let providerToRegister: PreviewProvider | undefined;

function coordinate(props: Record<string, unknown> = {}) {
	return render(MkPluginUrlPreview, { props: { url: input.href, detail: true, revealed: true, source: context.source, ...props }, global: globals });
}

function card(response: PreviewResponse = data(), ctx = context) {
	return render(FxPreview, { props: { input, data: response, context: ctx }, global: globals });
}

function retryCard(response: PreviewResponse = { state: 'pending' }) {
	return render(provider.component as typeof FxPreview, { props: { input, data: response, context }, global: globals });
}

async function flushPreview(): Promise<void> {
	for (let step = 0; step < 12; step++) await nextTick();
}

function previewCalls() {
	return api.mock.calls.filter(call => call[0].endsWith('/preview'));
}

function prepareCalls(kind?: string) {
	return api.mock.calls.filter(call => call[0].endsWith('/media/prepare') && (kind == null || call[1]?.kind === kind));
}

function streamCalls() {
	return api.mock.calls.filter(call => call[0].endsWith('/media/video-stream'));
}

// streamUrl is the playback URL the backend issues for a video (#154)。
function streamUrl(params: Record<string, unknown>): string {
	const q = new URLSearchParams({ postId: String(params.postId), target: String(params.target), index: String(params.index), noteId: String(params.noteId), src: '0123456789abcdef0123456789abcdef', _mu: 'u.1.sig' });
	return `/api/plugin/fxtwitter-preview/media/video-range?${q.toString()}`;
}

function publicFetchCalls() {
	return fetchMock.mock.calls.filter(([url]) => String(url).includes('/public-media/'));
}

function retryButton(view: ReturnType<typeof retryCard>): HTMLButtonElement {
	const button = view.container.querySelector<HTMLButtonElement>('[data-fx-preview-retry]');
	expect(button).not.toBeNull();
	return must(button);
}

function mixedData() {
	const response = data();
	response.post.images = [{ url: '/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=note-1', alt: 'main photo' }];
	response.post.quote = { id: '9876543210', url: 'https://x.com/bob/status/9876543210', text: 'quoted body', author: { name: 'Bob', screenName: 'bob' }, images: [{ url: '/api/plugin/fxtwitter-preview/media/1234567890/quote-image/0?noteId=note-1', alt: 'quote photo' }], hasVideo: true, videos: [videoDescriptor(quoteVideoURL, 'x-video-quote')] };
	return response;
}

function must<T>(value: T | null | undefined): T {
	if (value == null) throw new Error('Required fixture element is missing');
	return value;
}

beforeEach(() => {
	api = vi.fn(async (path: string, params: Record<string, string>) => {
		if (path.endsWith('/capabilities')) return { externalFetchEnabled: true };
		if (path.endsWith('/preview')) return data();
		if (path.endsWith('/media/video-stream')) return { url: streamUrl(params) };
		if (path.endsWith('/media/prepare')) {
			const isVideo = params.kind === 'video';
			return {
				url: `/api/plugin/fxtwitter-preview/public-media/0123456789abcdef0123456789abcdef.${isVideo ? 'mp4' : 'png'}`,
				contentType: isVideo ? 'video/mp4' : 'image/png',
				expiresAt: '2026-11-14T00:10:00Z',
				size: 3,
			};
		}
		throw new Error(`unexpected ${path}`);
	});
	media = vi.fn(async () => new Response(new Blob(['png'], { type: 'image/png' }), { headers: { 'Content-Type': 'image/png' } }));
	viewer = vi.fn(async () => undefined);
	publicImageResponse = () => new Response('png', { status: 200, headers: { 'Content-Type': 'image/png', 'Content-Length': '3' } });
	publicVideoResponse = () => new Response('mp4', { status: 200, headers: { 'Content-Type': 'video/mp4', 'Content-Length': '3' } });
	initApi(api as PluginHost['api'], media as PluginHost['fetch'], viewer);
	Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: vi.fn(() => `blob:fx-${crypto.randomUUID()}`) });
	Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: vi.fn() });
	Object.defineProperty(window.document, 'visibilityState', { configurable: true, value: 'visible' });
	fetchMock.mockIf(request => {
		const pathname = new URL(request.url).pathname;
		return pathname === '/url' || pathname.startsWith('/api/plugin/fxtwitter-preview/public-media/');
	}, request => {
		const url = new URL(request.url);
		if (url.pathname === '/url') return new Response(JSON.stringify({ url: input.href, player: { url: null, width: null, height: null, allow: [] } }), { status: 200, headers: { 'Content-Type': 'application/json' } });
		if (url.pathname.endsWith('.png')) return publicImageResponse();
		if (url.pathname.endsWith('.mp4')) return publicVideoResponse();
		return new Response('', { status: 404 });
	});
	vi.stubGlobal('IntersectionObserver', class {
		constructor(callback: IntersectionObserverCallback) { intersect = visible => callback([{ isIntersecting: visible } as IntersectionObserverEntry], this as unknown as IntersectionObserver); }
		observe() { intersect(true); }
		disconnect() {}
	});
	preferState.nsfw = 'respect';
	preferState.confirmWhenRevealingSensitiveMedia = false;
	preferState.fxTwitterPreviewMode = 'media';
	setTimelineAutoOpen(true);
	const fxModePreference = preferReactive.fxTwitterPreviewMode ??= ref('media');
	fxModePreference.value = 'media';
	// The host test helper's Record type is wider than its lazily created runtime entries.
	const nsfwPreference = Object.entries(preferReactive).find(([key]) => key === 'nsfw')?.[1];
	if (nsfwPreference != null) nsfwPreference.value = 'respect';
});
afterEach(() => { cleanup(); vi.useRealTimers(); _resetPreviewsForTest(); vi.restoreAllMocks(); vi.unstubAllGlobals(); fetchMock.resetMocks(); });

function setTimelineAutoOpen(value: boolean): void {
	preferState.fxTwitterPreviewTimelineAutoOpen = value;
	if (!('fxTwitterPreviewTimelineAutoOpen' in preferReactive)) preferReactive.fxTwitterPreviewTimelineAutoOpen = ref(value);
	preferReactive.fxTwitterPreviewTimelineAutoOpen.value = value;
}

test('timeline opens the Fx card automatically by default with the same media as the note detail', async () => {
	await register();
	const view = coordinate({ detail: false });
	await waitFor(() => expect(view.getByText('public body')).toBeTruthy());
	expect(previewCalls()).toHaveLength(1);
	expect(previewCalls()[0][1]).toEqual({ noteId: 'note-1', postId: '1234567890' });
	await waitFor(() => expect(view.container.querySelector<HTMLButtonElement>('[data-fx-video-play]')?.disabled).toBe(false));
	expect(streamCalls()).toHaveLength(0);
});

test('timeline waits for the Fx action when automatic opening is off, and details still open automatically', async () => {
	setTimelineAutoOpen(false);
	await register();
	const timeline = coordinate({ detail: false });
	const manual = await timeline.findByRole('button', { name: 'FxTwitter' });
	await flushPreview();
	expect(previewCalls()).toHaveLength(0);
	await fireEvent.click(manual);
	await waitFor(() => expect(timeline.getByText('public body')).toBeTruthy());
	expect(previewCalls()).toHaveLength(1);
	timeline.unmount();
	const detail = coordinate();
	await waitFor(() => expect(detail.getByText('public body')).toBeTruthy());
	expect(previewCalls()).toHaveLength(2);
});

test('provider uses the saved three-mode preference and leaves guest cards to the native fallback', () => {
	expect(provider.requiresDetail).toBeUndefined();
	expect(provider.preferenceKey).toBe('fxTwitterPreviewMode');
	expect(provider.presentation?.(input, { ...context, detail: false, preferenceValue: 'media' })).toBe('automatic');
	expect(provider.presentation?.(input, { ...context, detail: false, preferenceValue: 'ogp' })).toBe('manual');
	setTimelineAutoOpen(false);
	expect(provider.presentation?.(input, { ...context, detail: false, preferenceValue: 'media' })).toBe('manual');
	expect(provider.presentation?.(input, { ...context, preferenceValue: 'media' })).toBe('automatic');
	expect(provider.presentation?.(input, { ...context, preferenceValue: 'ogp' })).toBe('manual');
	expect(provider.presentation?.(input, { ...context, preferenceValue: 'text' })).toBe('automatic');
	expect(provider.presentation?.(input, { ...context, preferenceValue: 'media' })).toBe('automatic');
});
test('OGP mode keeps the host URL card and waits for an explicit Fx action', async () => {
	const preference = Object.entries(preferReactive).find(([key]) => key === 'fxTwitterPreviewMode')?.[1];
	expect(preference).toBeDefined();
	preference!.value = 'ogp';
	await register();
	const view = coordinate();
	const manual = await view.findByRole('button', { name: 'FxTwitter' });
	// 本体の URL のカードは、プレビューの取得が済んでからツイートを開く (上流 2.4.0)。
	await waitFor(() => {
		const nativeTweet = view.container.querySelector<HTMLIFrameElement>('iframe[src^="https://platform.twitter.com/embed/index.html"]');
		expect(nativeTweet?.src).toContain('id=1234567890');
	});
	expect(api.mock.calls.filter(call => call[0].endsWith('/preview'))).toHaveLength(0);
	await fireEvent.click(manual);
	await waitFor(() => expect(api.mock.calls.filter(call => call[0].endsWith('/preview'))).toHaveLength(1));
	await waitFor(() => expect(view.getByText('public body')).toBeTruthy());
	expect(view.container.querySelector('iframe[src^="https://platform.twitter.com/embed/index.html"]')).toBeNull();
});
test('provider authorization failure returns to the host standard URL preview', async () => {
	api.mockImplementation(async path => {
		if (path.endsWith('/capabilities')) return { externalFetchEnabled: true };
		if (path.endsWith('/preview')) throw Object.assign(new Error('role denied'), { status: 403 });
		throw new Error(`unexpected ${path}`);
	});
	await register();
	const preference = Object.entries(preferReactive).find(([key]) => key === 'fxTwitterPreviewMode')?.[1];
	if (preference != null) preference.value = 'media';
	const view = coordinate();
	await waitFor(() => expect(api.mock.calls.some(call => call[0].endsWith('/preview'))).toBe(true));
	const nativeTweet = await waitFor(() => {
		const iframe = view.container.querySelector<HTMLIFrameElement>('iframe[src^="https://platform.twitter.com/embed/index.html"]');
		expect(iframe?.src).toContain('id=1234567890');
		return iframe;
	});
	expect(nativeTweet).not.toBeNull();
	expect(streamCalls()).toHaveLength(0);
});
test.each([{ revealed: false }, { active: false }, { inViewport: false }, { source: null }])('direct loader refuses gated context %j', async patch => {
	await expect(loadPreview(input, { ...context, ...patch }, new AbortController().signal)).rejects.toThrow();
	expect(api).not.toHaveBeenCalled();
});
test('already aborted and abort-ignoring late responses cannot escape the loader', async () => {
	const aborted = new AbortController(); aborted.abort();
	await expect(loadPreview(input, context, aborted.signal)).rejects.toMatchObject({ name: 'AbortError' });
	let finish!: (value: PreviewResponse) => void;
	api.mockImplementation(() => new Promise(resolve => { finish = resolve; }));
	const controller = new AbortController();
	const pending = loadPreview(input, context, controller.signal);
	controller.abort(); finish(data());
	await expect(pending).rejects.toMatchObject({ name: 'AbortError' });
});

test('eight pending polls settle with an explicit bounded retry that can become ready', async () => {
	vi.useFakeTimers();
	api.mockImplementation(async path => path.endsWith('/capabilities') ? { externalFetchEnabled: true } : { state: 'pending', post: data().post, body: 'audit body' });
	await register(); const view = coordinate(); await flushPreview();
	await vi.advanceTimersByTimeAsync(10_500); await flushPreview();
	expect(previewCalls()).toHaveLength(8);
	expect(retryButton(view).disabled).toBe(false);
	expect(view.container.textContent).not.toContain('public body');
	expect(view.container.textContent).not.toContain('audit body');
	await vi.advanceTimersByTimeAsync(60_000); await flushPreview();
	expect(previewCalls()).toHaveLength(8);
	api.mockResolvedValue(data());
	await fireEvent.click(retryButton(view)); await flushPreview();
	expect(previewCalls()).toHaveLength(9);
	expect(view.getByText('public body')).toBeTruthy();
	expect(view.container.querySelector('[data-fx-preview-retry]')).toBeNull();
});

test.each([-60_000, 0, 18_000, 3_600_000])('poll timing does not depend on the device clock (server is %i ms ahead)', async skew => {
	vi.useFakeTimers();
	// サーバーの時計が端末より skew だけ進んでいる (端末の時計が遅れている) 状況を、nextPollAt で作る。
	const serverNextPoll = () => new Date(Date.now() + skew + 2_000).toISOString();
	api.mockImplementationOnce(async () => ({ state: 'pending', nextPollAt: serverNextPoll() }))
		.mockImplementationOnce(async () => ({ state: 'pending', nextPollAt: serverNextPoll() }))
		.mockResolvedValue(data());
	const pending = loadPreview(input, context, new AbortController().signal); await flushPreview();
	await vi.advanceTimersByTimeAsync(499); expect(previewCalls()).toHaveLength(1);
	await vi.advanceTimersByTimeAsync(1); expect(previewCalls()).toHaveLength(2);
	await vi.advanceTimersByTimeAsync(999); expect(previewCalls()).toHaveLength(2);
	await vi.advanceTimersByTimeAsync(1); await expect(pending).resolves.toMatchObject({ state: 'ready' });
});

test('the dots animation is shown while the host loads the first preview and is replaced by the post', async () => {
	let finish!: (value: PreviewResponse) => void;
	api.mockImplementation(async path => path.endsWith('/capabilities') ? { externalFetchEnabled: true } : await new Promise(resolve => { finish = resolve; }));
	await register(); const view = coordinate(); await flushPreview();
	const loading = view.container.querySelector('[data-fx-preview-loading]');
	expect(loading?.getAttribute('role')).toBe('status');
	expect(loading?.querySelectorAll('span[aria-hidden="true"] > span')).toHaveLength(3);
	finish(data()); await flushPreview();
	await waitFor(() => expect(view.getByText('public body')).toBeTruthy());
	expect(view.container.querySelector('[data-fx-preview-loading]')).toBeNull();
});

test('retry is single flight and a rejected batch stays retryable after cooldown', async () => {
	vi.useFakeTimers();
	let reject!: (reason: Error) => void;
	api.mockImplementationOnce(() => new Promise((_resolve, fail) => { reject = fail; }));
	const view = retryCard();
	const button = retryButton(view);
	button.click(); button.click(); button.click(); await flushPreview();
	expect(previewCalls()).toHaveLength(1);
	expect(view.container.querySelector('[data-fx-preview-loading]')).toBeTruthy();
	expect(view.container.querySelector('[data-fx-preview-retry]')).toBeNull();
	reject(new Error('temporary failure')); await flushPreview();
	expect(view.container.querySelector('[data-fx-preview-error]')).toBeTruthy();
	expect(retryButton(view).disabled).toBe(true);
	for (let click = 0; click < 10; click++) button.click();
	await vi.advanceTimersByTimeAsync(999); expect(previewCalls()).toHaveLength(1); expect(retryButton(view).disabled).toBe(true);
	await vi.advanceTimersByTimeAsync(1); expect(retryButton(view).disabled).toBe(false);
	api.mockResolvedValue(data()); await fireEvent.click(retryButton(view)); await flushPreview();
	expect(view.getByText('public body')).toBeTruthy(); expect(previewCalls()).toHaveLength(2);
});

test('a manually retried pending batch also stops at eight without background polling', async () => {
	vi.useFakeTimers(); api.mockResolvedValue({ state: 'pending' });
	const view = retryCard(); await fireEvent.click(retryButton(view)); await flushPreview();
	await vi.advanceTimersByTimeAsync(10_500); await flushPreview();
	expect(previewCalls()).toHaveLength(8); expect(retryButton(view).disabled).toBe(true);
	await vi.advanceTimersByTimeAsync(60_000); expect(previewCalls()).toHaveLength(8); expect(retryButton(view).disabled).toBe(false);
});

test.each(['unmount', 'cw', 'inactive', 'viewport', 'source', 'input', 'session', 'parent'] as const)('retry aborts and rejects late publication on %s change', async change => {
	let finish!: (value: PreviewResponse) => void;
	api.mockImplementation(() => new Promise(resolve => { finish = resolve; }));
	const view = retryCard(); await fireEvent.click(retryButton(view)); await flushPreview();
	const signal = previewCalls()[0][2].signal;
	if (change === 'unmount') view.unmount();
	else if (change === 'session') { initApi(api as PluginHost['api'], media as PluginHost['fetch'], viewer); await nextTick(); } else if (change === 'input') await view.rerender({ input: { kind: 'url', href: 'https://x.com/bob/status/9876543210' } });
	else if (change === 'parent') await view.rerender({ data: { state: 'disabled' } });
	else await view.rerender({ context: { ...context, ...(change === 'cw' ? { revealed: false } : change === 'inactive' ? { active: false } : change === 'viewport' ? { inViewport: false } : { source: { kind: 'note', noteId: 'note-2' } }) } });
	expect(signal.aborted).toBe(true);
	finish(data()); await flushPreview();
	expect(view.queryByText('public body')).toBeNull(); expect(media).not.toHaveBeenCalled();
	if (change === 'cw' || change === 'inactive' || change === 'viewport') {
		expect(retryButton(view).disabled).toBe(true);
		await view.rerender({ context }); expect(retryButton(view).disabled).toBe(false);
		expect(previewCalls()).toHaveLength(1);
		api.mockResolvedValue(data()); await fireEvent.click(retryButton(view)); await flushPreview();
		expect(view.getByText('public body')).toBeTruthy(); expect(previewCalls()).toHaveLength(2);
	}
});

test('a pending timeline card can be retried without the note detail', async () => {
	api.mockResolvedValue(data());
	const view = render(provider.component as typeof FxPreview, { props: { input, data: { state: 'pending' }, context: { ...context, detail: false } }, global: globals });
	expect(retryButton(view).disabled).toBe(false);
	await fireEvent.click(retryButton(view)); await flushPreview();
	expect(previewCalls()).toHaveLength(1);
	expect(view.getByText('public body')).toBeTruthy();
});

test('retry overrides are discarded on note ownership change and use only the new source', async () => {
	api.mockResolvedValue(data()); const view = retryCard();
	await fireEvent.click(retryButton(view)); await flushPreview(); expect(view.getByText('public body')).toBeTruthy();
	await view.rerender({ context: { ...context, source: { kind: 'note', noteId: 'note-2' } } });
	expect(view.queryByText('public body')).toBeNull();
	api.mockResolvedValue({ state: 'pending', post: data().post });
	await fireEvent.click(retryButton(view)); await flushPreview();
	expect(previewCalls()[1][1]).toEqual({ noteId: 'note-2', postId: '1234567890' });
	expect(view.queryByText('public body')).toBeNull(); view.unmount();
});

test.each(['success', 'failure'] as const)('main and quote photos coexist with their videos after image %s', async result => {
	if (result === 'failure') publicImageResponse = () => new Response('', { status: 503 });
	const view = card(mixedData());
	await waitFor(() => {
		expect(view.container.querySelector('[data-fx-video-target="main"] [data-fx-video-play]')).toBeTruthy();
		expect(view.container.querySelector('[data-fx-video-target="quote"] [data-fx-video-play]')).toBeTruthy();
	});
	if (result === 'success') {
		await waitFor(() => {
			expect(view.container.querySelector('img[alt="main photo"]')).toBeTruthy();
			expect(view.container.querySelector('img[alt="quote photo"]')).toBeTruthy();
		});
		expect(view.container.querySelector('a[href="https://x.com/i/status/1234567890"]')).toBeNull();
		expect(view.container.querySelector('a[href="https://x.com/i/status/9876543210"]')).toBeNull();
	} else {
		await waitFor(() => expect(view.getByText(/^メディアを読み込めませんでした。/)).toBeTruthy());
		expect(view.container.querySelector('a[href="https://x.com/i/status/1234567890"]')).toBeTruthy();
		expect(view.container.querySelector('a[href="https://x.com/i/status/9876543210"]')).toBeTruthy();
	}
	expect(view.container.querySelector('iframe')).toBeNull();
	expect(prepareCalls().map(call => call[1]?.kind)).toEqual(expect.arrayContaining(['image', 'quote-image']));
	expect(streamCalls()).toHaveLength(0);
	expect(publicFetchCalls().every(([, options]) => options?.credentials === 'omit')).toBe(true);
});

test('a pending card whose server time is far ahead of the device clock waits at most two seconds', async () => {
	vi.useFakeTimers(); const view = retryCard({ state: 'pending', nextPollAt: new Date(Date.now() + 20_000).toISOString() });
	expect(retryButton(view).disabled).toBe(true);
	await vi.advanceTimersByTimeAsync(1_999); expect(retryButton(view).disabled).toBe(true);
	await vi.advanceTimersByTimeAsync(1); expect(retryButton(view).disabled).toBe(false); expect(previewCalls()).toHaveLength(0);
});

test('a newly mounted pending card respects the server retry time without issuing work', async () => {
	vi.useFakeTimers(); const view = retryCard({ state: 'pending', nextPollAt: new Date(Date.now() + 2_000).toISOString() });
	expect(retryButton(view).disabled).toBe(true);
	await fireEvent.click(retryButton(view)); expect(previewCalls()).toHaveLength(0);
	await vi.advanceTimersByTimeAsync(1_999); expect(retryButton(view).disabled).toBe(true);
	await vi.advanceTimersByTimeAsync(1); expect(retryButton(view).disabled).toBe(false); expect(previewCalls()).toHaveLength(0);
});

test('a session change during an initial loader request rejects its late public body', async () => {
	let finish!: (value: PreviewResponse) => void;
	api.mockImplementation(() => new Promise(resolve => { finish = resolve; }));
	const pending = loadPreview(input, context, new AbortController().signal);
	initApi(api as PluginHost['api'], media as PluginHost['fetch'], viewer); finish(data());
	await expect(pending).rejects.toMatchObject({ name: 'AbortError' });
});

test('main and quoted videos open as separate native viewer items without embedding a whole post', async () => {
	const view = card(mixedData()); await flushPreview();
	const buttons = view.container.querySelectorAll<HTMLButtonElement>('[data-fx-video-play]');
	expect(buttons).toHaveLength(2);
	await fireEvent.click(buttons[0]);
	await waitFor(() => expect(viewer).toHaveBeenCalledTimes(1));
	expect(viewer.mock.calls[0][0]).toHaveLength(1);
	expect(viewer.mock.calls[0][0][0]).toMatchObject({ type: 'video', id: '1234567890:video:0', filename: 'x-1234567890-1.mp4' });
	await fireEvent.click(buttons[1]);
	await waitFor(() => expect(viewer).toHaveBeenCalledTimes(2));
	expect(viewer.mock.calls[1][0][0]).toMatchObject({ type: 'video', id: '9876543210:video:0', filename: 'x-9876543210-1.mp4' });
	// 一括で読まずに、再生用の URL をビューアへ渡す (#154)。
	expect(streamCalls().map(call => call[1])).toEqual([
		{ noteId: 'note-1', postId: '1234567890', target: 'main', index: 0, playbackUrl: videoURL },
		{ noteId: 'note-1', postId: '1234567890', target: 'quote', index: 0, playbackUrl: quoteVideoURL },
	]);
	expect(viewer.mock.calls[0][0][0].url).toBe(streamUrl({ noteId: 'note-1', postId: '1234567890', target: 'main', index: 0 }));
	expect(viewer.mock.calls[0][0][0].blob).toBeUndefined();
	expect(prepareCalls('video')).toHaveLength(0);
	expect(fetchMock.mock.calls.some(([url]) => String(url).endsWith('.mp4'))).toBe(false);
	expect(fetchMock.mock.calls.every(([, options]) => options?.credentials === 'omit')).toBe(true);
	expect(view.container.querySelector('iframe')).toBeNull();
	expect(view.queryByText('Xで投稿を開く')).toBeNull();
});
test('unrevealed detail CW opens, collapses, aborts, and rejects its late result', async () => {
	let finish!: (value: PreviewResponse) => void;
	api.mockImplementation(async path => path.endsWith('/capabilities') ? { externalFetchEnabled: true } : new Promise(resolve => { finish = resolve; }));
	await register();
	const view = coordinate({ revealed: false });
	await nextTick(); expect(api).toHaveBeenCalledTimes(1);
	await view.rerender({ revealed: true });
	await waitFor(() => expect(api).toHaveBeenCalledTimes(2));
	const signal = api.mock.calls[1][2].signal;
	await view.rerender({ revealed: false });
	expect(signal.aborted).toBe(true);
	finish(data()); await nextTick(); await nextTick();
	expect(view.queryByText('public body')).toBeNull(); expect(media).not.toHaveBeenCalled();
});
test.each([null, false])('guest or globally disabled setup leaves URL previews to the host: %s', async mode => {
	if (mode === false) api.mockResolvedValue({ externalFetchEnabled: false });
	const host = fixtureHost(mode === null ? null : undefined);
	const registered = vi.fn(); await plugin.setup({ ...host, preview: { register: registered } });
	expect(registered.mock.calls).toHaveLength(0); expect(media).not.toHaveBeenCalled();
	expect(api.mock.calls.every(call => call[0].endsWith('/capabilities'))).toBe(true);
});
test('video bytes are requested only after an explicit play action and never create an iframe', async () => {
	const view = card();
	await nextTick();
	expect(fetchMock).not.toHaveBeenCalled();
	const button = must(view.container.querySelector<HTMLButtonElement>('[data-fx-video-play]'));
	await fireEvent.click(button);
	await waitFor(() => expect(viewer).toHaveBeenCalledTimes(1));
	// 動画の中身はここでは読まない。ビューアの <video> が Range で読む (#154)。
	expect(fetchMock).not.toHaveBeenCalled();
	expect(streamCalls()).toHaveLength(1);
	expect(URL.createObjectURL).not.toHaveBeenCalled();
	expect(view.container.querySelector('iframe,script,link[rel="preconnect"]')).toBeNull();
});
test('viewer rejection can be retried without retaining an unused video object URL', async () => {
	viewer.mockRejectedValueOnce(new Error('viewer unavailable'));
	const view = card();
	await fireEvent.click(must(await view.findByRole('button', { name: '動画を再生' })));
	await fireEvent.click(await view.findByRole('button', { name: '再試行' }));
	await waitFor(() => expect(viewer).toHaveBeenCalledTimes(2));
	expect(URL.createObjectURL).not.toHaveBeenCalled();
});
test('timeline plays video after an explicit play action like the note detail', async () => {
	const view = card(data(), { ...context, detail: false });
	await nextTick();
	expect(fetchMock).not.toHaveBeenCalled();
	await fireEvent.click(must(view.container.querySelector<HTMLButtonElement>('[data-fx-video-play]')));
	await waitFor(() => expect(viewer).toHaveBeenCalledTimes(1));
	expect(view.container.querySelector('iframe')).toBeNull();
});

test.each(['deleted', 'suspended', 'private', 'blocked', 'unavailable', 'unknown', 'fetch_failed', 'protected'])('backend unavailable reason %s survives normalization without public audit fallback', async reason => {
	api.mockResolvedValue({ state: 'unavailable', unavailableReason: reason, body: 'private audit text', post: data().post });
	const response = await loadPreview(input, context, new AbortController().signal);
	expect(response).toEqual({ state: 'unavailable', unavailableReason: reason });
	const view = card(response);
	expect(view.container.textContent).not.toContain('private audit text');
	expect(view.container.querySelector('[data-fx-unavailable-reason]')?.getAttribute('data-fx-unavailable-reason')).toBe(reason);
});
test.each(['deleted', 'unknown', 'protected'])('quoted unavailable %s stays separate from the outer post', async reason => {
	const response = data(); Object.assign(response.post, { quoteUnavailableReason: reason });
	api.mockResolvedValueOnce(response);
	const normalized = await loadPreview(input, context, new AbortController().signal);
	expect(normalized.post).toHaveProperty('quoteUnavailableReason', reason);
	const view = card(normalized);
	expect(view.getByText('public body')).toBeTruthy();
	expect(view.container.querySelector('[data-fx-quote-unavailable]')?.getAttribute('data-fx-quote-unavailable')).toBe(reason);
});
test('media is revoked and late media cannot revive after source-note switch', async () => {
	let finish!: (value: Response) => void;
	publicImageResponse = () => new Promise(resolve => { finish = resolve; });
	const response = data(); response.post.images = [{ url: '/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=note-1', alt: 'accurate alt' }];
	const view = card(response);
	await waitFor(() => expect(publicFetchCalls()).toHaveLength(1));
	const signal = publicFetchCalls()[0][1]?.signal as AbortSignal;
	await view.rerender({ context: { ...context, source: null } });
	expect(signal.aborted).toBe(true);
	finish(new Response(new Blob(['png'], { type: 'image/png' }), { headers: { 'Content-Type': 'image/png' } }));
	await nextTick(); await nextTick(); await nextTick();
	expect(view.container.querySelector('img')).toBeNull();
	expect(URL.createObjectURL).not.toHaveBeenCalled();
});
test.each(['image/svg+xml', 'text/html', 'application/octet-stream'])('unsafe Blob MIME %s never reaches an image or viewer', async mime => {
	publicImageResponse = () => new Response('bad', { status: 200, headers: { 'Content-Type': mime, 'Content-Length': '3' } });
	const response = data(); response.post.images = [{ url: '/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=note-1' }];
	const view = card(response);
	await waitFor(() => expect(publicFetchCalls()).toHaveLength(1));
	await waitFor(() => expect(view.getByText(/メディアを読み込めませんでした/)).toBeTruthy());
	expect(URL.createObjectURL).not.toHaveBeenCalled();
	expect(view.container.querySelector('img')).toBeNull(); expect(viewer).not.toHaveBeenCalled();
});

test('actual CW button drives the current coordinator with the note-detail binding', async () => {
	await register();
	const showContent = ref(false);
	const note = { id: 'note-1', cw: 'warning', text: input.href };
	// Independent test wrappers exercise the real CW button and coordinator without adding production components.
	// eslint-disable-next-line vue/one-component-per-file
	const Wrapper = defineComponent({
		components: { MkCwButton, MkPluginUrlPreview },
		setup: () => ({ showContent, note, url: input.href }),
		template: '<MkCwButton v-model="showContent" :text="note.text"/><div v-show="note.cw == null || showContent"><MkPluginUrlPreview :url="url" :detail="true" :revealed="note.cw == null || showContent" :source="{ kind: \'note\', noteId: note.id }"/></div>',
	});
	const view = render(Wrapper, { global: globals });
	await nextTick(); expect(api).toHaveBeenCalledTimes(1);
	await fireEvent.click(view.getByRole('button'));
	await waitFor(() => expect(view.getByText('public body')).toBeTruthy());
	await fireEvent.click(view.getAllByRole('button')[0]);
	await nextTick(); expect(view.queryByText('public body')).toBeNull();
});
test.each(['window.document', 'viewport'])('current coordinator gates and aborts %s work', async gate => {
	api.mockImplementation(async path => path.endsWith('/capabilities') ? { externalFetchEnabled: true } : new Promise(() => undefined));
	if (gate === 'window.document') Object.defineProperty(window.document, 'visibilityState', { configurable: true, value: 'hidden' });
	else vi.stubGlobal('IntersectionObserver', class { constructor(callback: IntersectionObserverCallback) { intersect = value => callback([{ isIntersecting: value } as IntersectionObserverEntry], this as unknown as IntersectionObserver); } observe() {} disconnect() {} });
	await register(); coordinate(); await nextTick(); expect(api).toHaveBeenCalledTimes(1);
	if (gate === 'window.document') { Object.defineProperty(window.document, 'visibilityState', { configurable: true, value: 'visible' }); window.document.dispatchEvent(new Event('visibilitychange')); } else intersect(true);
	await waitFor(() => expect(api).toHaveBeenCalledTimes(2));
	const signal = api.mock.calls[1][2].signal;
	if (gate === 'window.document') { Object.defineProperty(window.document, 'visibilityState', { configurable: true, value: 'hidden' }); window.document.dispatchEvent(new Event('visibilitychange')); } else intersect(false);
	await nextTick(); expect(signal.aborted).toBe(true); expect(media).not.toHaveBeenCalled();
});
test('source-note switch aborts the old request and ignores its late result', async () => {
	const finish: Array<(value: PreviewResponse) => void> = [];
	api.mockImplementation(async path => path.endsWith('/capabilities') ? { externalFetchEnabled: true } : new Promise(resolve => { finish.push(resolve); }));
	await register(); const view = coordinate();
	await waitFor(() => expect(finish).toHaveLength(1)); const signal = api.mock.calls[1][2].signal;
	await view.rerender({ source: { kind: 'note', noteId: 'note-2' } });
	await waitFor(() => expect(finish).toHaveLength(2)); expect(signal.aborted).toBe(true);
	finish[0](data()); await nextTick(); await nextTick(); expect(view.queryByText('public body')).toBeNull();
	const next = data(); next.post.text = 'new note'; finish[1](next);
	await waitFor(() => expect(view.getByText('new note')).toBeTruthy());
});
test.each(['cw', 'inactive', 'source'])('ready media is revoked on %s change', async change => {
	const response = data(); response.post.images = [{ url: '/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=note-1', alt: 'image alt' }];
	const view = card(response);
	await waitFor(() => expect(view.container.querySelector('img[alt="image alt"]')).toBeTruthy());
	const blobURL = must(view.container.querySelector('img')).getAttribute('src');
	await view.rerender({ context: { ...context, ...(change === 'cw' ? { revealed: false } : change === 'inactive' ? { active: false } : { source: null }) } });
	expect(view.container.querySelector('img')).toBeNull(); expect(URL.revokeObjectURL).toHaveBeenCalledWith(blobURL);
});
test('ready photos remain owned offscreen and re-entry does not refetch them', async () => {
	const response = data(); response.post.images = [{ url: '/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=note-1', alt: 'retained offscreen photo' }];
	const view = card(response);
	await waitFor(() => expect(view.container.querySelector('img[alt="retained offscreen photo"]')).toBeTruthy());
	const image = must(view.container.querySelector('img[alt="retained offscreen photo"]'));
	const objectUrl = image.getAttribute('src');
	const fetchCount = publicFetchCalls().length;
	const prepareCount = prepareCalls('image').length;
	await view.rerender({ context: { ...context, inViewport: false } });
	expect(view.container.querySelector('img[alt="retained offscreen photo"]')?.getAttribute('src')).toBe(objectUrl);
	await view.rerender({ context });
	expect(view.container.querySelector('img[alt="retained offscreen photo"]')?.getAttribute('src')).toBe(objectUrl);
	expect(publicFetchCalls()).toHaveLength(fetchCount);
	expect(prepareCalls('image')).toHaveLength(prepareCount);
});
test.each([
	['another post', { postId: '9999999999' }],
	['another video', { index: 1 }],
	['the quoted video', { target: 'quote' }],
	['another note', { noteId: 'note-2' }],
])('a playback URL for %s is not opened (#154)', async (_why, change) => {
	api.mockImplementation(async (path: string, params: Record<string, unknown>) => {
		if (path.endsWith('/media/video-stream')) return { url: streamUrl({ ...params, ...change }) };
		throw new Error(`unexpected ${path}`);
	});
	const view = card();
	await fireEvent.click(must(await view.findByRole('button', { name: '動画を再生' })));
	await waitFor(() => expect(view.getByRole('status').textContent).toContain('動画を読み込めませんでした'));
	expect(viewer).not.toHaveBeenCalled();
});
test('CW collapse aborts an in-flight video start before the playback URL reaches the viewer', async () => {
	let finish!: (value: { url: string }) => void;
	api.mockImplementation(async (path: string) => {
		if (path.endsWith('/media/video-stream')) return new Promise(resolve => { finish = resolve; });
		throw new Error(`unexpected ${path}`);
	});
	const view = card();
	await fireEvent.click(must(await view.findByRole('button', { name: '動画を再生' })));
	await waitFor(() => expect(streamCalls()).toHaveLength(1));
	const signal = streamCalls()[0][2].signal as AbortSignal;
	await view.rerender({ context: { ...context, revealed: false } });
	expect(signal.aborted).toBe(true);
	finish({ url: streamUrl({ noteId: 'note-1', postId: '1234567890', target: 'main', index: 0 }) });
	await flushPreview();
	expect(fetchMock).not.toHaveBeenCalled();
	expect(viewer).not.toHaveBeenCalled();
});
test.each([
	'https://media.example/a.png', '//evil.test/api/plugin/fxtwitter-preview/media/1234567890/image/0',
	'/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=other',
	'/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=note-1&noteId=other',
	'/api/plugin/fxtwitter-preview/media/999/image/0?noteId=note-1',
	'/api/plugin/fxtwitter-preview/media/1234567890/image/0/extra?noteId=note-1',
	'/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=note-1#fragment',
])('strict proxy rejects %s before any fetch', async path => {
	const response = data(); response.post.images = [{ url: path }];
	card(response); await nextTick(); await nextTick(); expect(media).not.toHaveBeenCalled();
});
test('session change clears owned media and revokes object URLs', async () => {
	const response = data(); response.post.images = [{ url: '/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=note-1' }];
	const view = card(response); await waitFor(() => expect(view.container.querySelector('img')).toBeTruthy());
	const blobURL = must(view.container.querySelector('img')).getAttribute('src');
	initApi(api as PluginHost['api'], media as PluginHost['fetch'], viewer); await nextTick();
	expect(view.container.querySelector('img')).toBeNull(); expect(URL.revokeObjectURL).toHaveBeenCalledWith(blobURL);
});
test('source matcher rejects forged, non-HTTPS and non-status identities', () => {
	expect(statusID(input)).toBe('1234567890');
	for (const href of ['https://x.com/a/status/1234567890/video/1', 'https://x.com/a/status/1234567890/photo/4']) expect(statusID({ kind: 'url', href })).toBe('1234567890');
	for (const href of ['https://x.com/a/status/123/video/5', 'https://x.com/a/status/123/video', 'https://x.com/a/status/123/media/1', 'https://x.com/a/status/123/video/1/extra', 'http://x.com/a/status/123', 'https://x.com.evil.test/a/status/123', 'https://user@x.com/a/status/123', 'https://x.com:444/a/status/123', 'https://x.com/a/status/nope', 'https://x.com/a/status/123/extra', 'https://x.com/invalid!/status/123']) expect(statusID({ kind: 'url', href })).toBeNull();
});

test('safe authenticated Blob opens with separate filename, accurate alt and sensitivity', async () => {
	const response = data(); response.post.images = [{ url: '/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=note-1', alt: 'image description', width: 600, height: 400 }]; response.post.isSensitive = true;
	const view = card(response);
	await waitFor(() => expect(view.container.querySelector('img[alt="image description"]')).toBeTruthy());
	await fireEvent.click(must(view.container.querySelector('[data-sensitive-media-kind="image"] [data-sensitive-media-reveal]')));
	await waitFor(() => expect(view.queryByRole('button', { name: 'image description' })).toBeTruthy());
	await fireEvent.click(view.getByRole('button', { name: 'image description' }));
	expect(viewer).toHaveBeenCalledWith([expect.objectContaining({ type: 'image', filename: 'x-1234567890-1', alt: 'image description', isSensitive: true, initiallyRevealed: true, width: 600, height: 400 })], '1234567890:0');
	expect(viewer.mock.calls[0][0][0].blob?.type).toBe('image/png');
	expect(prepareCalls('image')[0][1]).toMatchObject({ noteId: 'note-1', postId: '1234567890', kind: 'image', index: 0 });
	expect(publicFetchCalls()[0][1]).toMatchObject({ method: 'GET', credentials: 'omit', mode: 'same-origin', cache: 'default', signal: expect.any(AbortSignal) });
});
test.each([
	'https://evil.example/api/plugin/fxtwitter-preview/media/video/1234567890/main/0?noteId=note-1&token=opaque',
	'/api/plugin/fxtwitter-preview/media/video/9999999999/main/0?noteId=note-1&token=opaque',
	'/api/plugin/fxtwitter-preview/media/video/1234567890/quote/0?noteId=note-1&token=opaque',
	'/api/plugin/fxtwitter-preview/media/video/1234567890/main/0?noteId=note-1&noteId=other&token=opaque',
	'/api/plugin/fxtwitter-preview/media/video/1234567890/main/0?noteId=note-1&token=opaque&extra=x',
])('playback capability must match this post and selected video: %s', async playbackUrl => {
	const response = data(); response.post.videos = [videoDescriptor(playbackUrl)];
	const view = card(response);
	await fireEvent.click(must(await view.findByRole('button', { name: '動画を再生' })));
	await waitFor(() => expect(view.getByRole('status').textContent).toContain('動画を読み込めませんでした'));
	expect(streamCalls()).toHaveLength(0);
	expect(viewer).not.toHaveBeenCalled();
	expect(view.getByText('Xで投稿を開く').getAttribute('href')).toBe('https://x.com/i/status/1234567890');
});
const posterPath = '/api/plugin/fxtwitter-preview/media/1234567890/poster/0?noteId=note-1';
const imagePath = (index: number) => `/api/plugin/fxtwitter-preview/media/1234567890/image/${index}?noteId=note-1`;

test.each([
	{ images: 2, videos: 1, layout: '3' },
	{ images: 3, videos: 1, layout: '4' },
	{ images: 1, videos: 2, layout: '3' },
])('images and videos share one grid ($images images, $videos videos)', async ({ images, videos, layout }) => {
	const response = data();
	response.post.images = Array.from({ length: images }, (_, index) => ({ url: imagePath(index) }));
	response.post.videos = Array.from({ length: videos }, () => videoDescriptor());
	response.post.isSensitive = true;
	const view = card(response);
	await waitFor(() => expect(view.container.querySelectorAll('[data-fx-media-grid]')).toHaveLength(1));
	const grid = must(view.container.querySelector('[data-fx-media-grid]'));
	expect(grid.getAttribute('data-media-count')).toBe(layout);
	expect(grid.querySelectorAll('[data-fx-video-tile] [data-fx-video-target="main"]')).toHaveLength(videos);
	expect(view.container.querySelectorAll('[data-sensitive-media-reveal]')).toHaveLength(1);
	await fireEvent.click(must(view.container.querySelector('[data-sensitive-media-reveal]')));
	await waitFor(() => expect(view.container.querySelectorAll<HTMLButtonElement>('[data-fx-video-play]:not([disabled])')).toHaveLength(videos));
});

test('a single video uses the 16:9 grid and shows the play icon with its duration', async () => {
	const response = data();
	response.post.images = [];
	response.post.videos = [videoDescriptor()];
	const view = card(response);
	const grid = must(await waitFor(() => view.container.querySelector<HTMLElement>('[data-fx-media-grid]')));
	expect(grid.getAttribute('data-media-count')).toBe('1');
	expect(grid.style.getPropertyValue('--fx-single-aspect')).toBe('');
	const pill = must(view.container.querySelector('[data-fx-video-play] [data-fx-video-play-pill]'));
	expect(pill.firstElementChild?.className).toBe('ti ti-player-play');
	expect(pill.lastElementChild?.textContent).toBe('1:05');
});

// YouTube の動画は、押したときだけ本体の前面の再生画面で開く。それまで YouTube へ
// 通信せず、本体の動画の取得も呼ばない。時間は出さない (#89)。
test('a YouTube video opens the host player only when pressed', async () => {
	youTube.open.mockClear();
	const props = { video: { provider: 'youtube' as const, providerVideoId: 'dQw4w9WgXcQ' }, index: 0, cachePostId: '1234567890', contentPostId: '1234567890', target: 'main' as const, context, revealed: true };
	const view = render(FxVideoPreview, { props, global: globals });
	await flushPreview();
	expect(youTube.open).not.toHaveBeenCalled();
	expect(view.container.querySelector('iframe')).toBeNull();
	expect(view.container.querySelector('[data-fx-video-duration]')).toBeNull();
	const button = must(view.container.querySelector<HTMLButtonElement>('[data-fx-video-play]'));
	expect(button.disabled).toBe(false);
	await fireEvent.click(button);
	expect(youTube.open).toHaveBeenCalledExactlyOnceWith('dQw4w9WgXcQ');
	expect(streamCalls()).toHaveLength(0);

	// 見せていない (センシティブの確認の前など) ときは押せない。形の合わない ID も開かない。
	youTube.open.mockClear();
	await view.rerender({ ...props, revealed: false });
	expect(button.disabled).toBe(true);
	await view.rerender({ ...props, video: { provider: 'youtube' as const, providerVideoId: '../evil' } });
	expect(must(view.container.querySelector<HTMLButtonElement>('[data-fx-video-play]')).disabled).toBe(true);
	expect(youTube.open).not.toHaveBeenCalled();
});

// ノートのカードの外 (x-mirror) では、サムネイルと動画の取得先を差し替えて使う (#95)。
// ノートの権限の確かめと取得の手順は使わず、渡された関数で読み、本体のビューアで開く。
test('a video with its own source reads the poster and the video from it', async () => {
	const poster = vi.fn(async (_signal: AbortSignal) => new Blob(['png'], { type: 'image/png' }));
	const video = vi.fn(async (_signal: AbortSignal) => '/api/plugin/x-mirror/video/range?postId=1001&index=0');
	const openViewer = vi.fn(async (_item: unknown) => {});
	const noNote: PreviewContext = { ...context, source: null };
	const props = { video: { provider: 'x' as const, durationMs: 12_300 }, source: { poster, video, openViewer }, index: 0, cachePostId: '1001', contentPostId: '1001', target: 'main' as const, context: noNote, revealed: true };
	const view = render(FxVideoPreview, { props, global: globals });
	await waitFor(() => expect(view.container.querySelector('[data-fx-video-play] img')?.getAttribute('src')).toMatch(/^blob:/));
	expect(view.container.querySelector('[data-fx-video-duration]')?.textContent).toBe('0:12');
	await fireEvent.click(must(view.container.querySelector<HTMLButtonElement>('[data-fx-video-play]')));
	await waitFor(() => expect(openViewer).toHaveBeenCalledTimes(1));
	expect(openViewer.mock.calls[0][0]).toMatchObject({ id: '1001:video:0', type: 'video', url: '/api/plugin/x-mirror/video/range?postId=1001&index=0', filename: 'x-1001-1.mp4' });
	expect(prepareCalls('poster')).toHaveLength(0);
	expect(streamCalls()).toHaveLength(0);

	// 動画を読めなければ、エラーを出して再試行できる。
	video.mockRejectedValueOnce(new Error('relay failed'));
	await fireEvent.click(must(view.container.querySelector<HTMLButtonElement>('[data-fx-video-play]')));
	await waitFor(() => expect(view.container.querySelector('[role="status"]')?.textContent).toBe('動画を読み込めませんでした。'));
	// 再試行しても直らない原因は、カードと同じ文言で出し、再試行を出さない (#155)。
	video.mockRejectedValueOnce(Object.assign(new Error('gone'), { status: 404, code: 'VIDEO_SOURCE_GONE' }));
	await fireEvent.click(view.getByText('再試行'));
	await waitFor(() => expect(view.container.querySelector('[role="status"]')?.textContent).toBe('Xで削除された動画です。'));
	expect(view.queryByText('再試行')).toBeNull();

	// 動画の取得先が無ければ押せない。見せていないときも押せない。
	await view.rerender({ ...props, source: { poster, openViewer } });
	expect(must(view.container.querySelector<HTMLButtonElement>('[data-fx-video-play]')).disabled).toBe(true);
	await view.rerender({ ...props, revealed: false });
	expect(must(view.container.querySelector<HTMLButtonElement>('[data-fx-video-play]')).disabled).toBe(true);
});

// サーバーが送る YouTube の動画は ID の形を確かめて残し、形が違えばほかの外部の動画と同じにする。
test('the loader keeps a well-formed YouTube video and demotes the rest', async () => {
	for (const [video, want] of [
		[{ provider: 'youtube', providerVideoId: 'dQw4w9WgXcQ' }, { provider: 'youtube', providerVideoId: 'dQw4w9WgXcQ' }],
		[{ provider: 'youtube', providerVideoId: 'not-an-id' }, { provider: 'external' }],
	] as const) {
		const response = data();
		response.post.videos = [];
		Object.assign(response.post, { video });
		api.mockResolvedValueOnce(response);
		const normalized = await loadPreview(input, context, new AbortController().signal);
		expect(normalized.post?.video).toEqual(want);
	}
});

test('the poster starts loading as soon as the grid reveals the video', async () => {
	const props = { video: { ...videoDescriptor(), posterUrl: posterPath }, index: 0, cachePostId: '1234567890', contentPostId: '1234567890', target: 'main' as const, context, revealed: false };
	const view = render(FxVideoPreview, { props, global: globals });
	await flushPreview();
	expect(prepareCalls('poster')).toHaveLength(0);
	await view.rerender({ ...props, revealed: true });
	await waitFor(() => expect(prepareCalls('poster')).toHaveLength(1));
	await waitFor(() => expect(view.container.querySelector('[data-fx-video-play] img')?.getAttribute('src')).toMatch(/^blob:/));
});

test.each([
	{ code: 'VIDEO_REMOVED_DMCA', text: '著作権の申し立てにより、Xで削除された動画です。', retry: false },
	{ code: 'VIDEO_SOURCE_FORBIDDEN', text: 'Xが動画の配信を拒否しました。', retry: false },
	{ code: 'VIDEO_SOURCE_GONE', text: 'Xで削除された動画です。', retry: false },
	{ code: 'VIDEO_SOURCE_TIMEOUT', text: 'Xからの応答が時間内にありませんでした。時間をおいて再試行してください。', retry: true },
	{ code: 'VIDEO_SOURCE_FAILED', text: 'Xから動画を取得できませんでした。時間をおいて再試行してください。', retry: true },
	{ code: 'SOMETHING_ELSE', text: '動画を読み込めませんでした。', retry: true },
])('video playback failure $code explains the cause', async ({ code, text, retry }) => {
	api.mockImplementation(async (path: string) => {
		if (path.endsWith('/media/video-stream')) throw Object.assign(new Error('video unavailable'), { status: 404, code });
		return data();
	});
	const view = card(data());
	await fireEvent.click(must(await view.findByRole('button', { name: '動画を再生' })));
	const status = must(await waitFor(() => must(view.container.querySelector('[data-fx-video-target="main"] [role="status"]'))));
	expect(status.textContent).toBe(text);
	expect(status.getAttribute('data-fx-video-error')).toBe(code);
	expect(view.queryByRole('button', { name: '再試行' }) != null).toBe(retry);
});

test('unsupported external video has no playback or source link', async () => {
	const response = data(); response.post.videos = []; response.post.video = { provider: 'external' };
	const view = card(response); await nextTick(); await nextTick();
	const play = view.container.querySelector<HTMLButtonElement>('[data-fx-video-play]');
	expect(play).not.toBeNull(); expect(play?.disabled).toBe(true);
	expect(view.container.querySelector('iframe')).toBeNull(); expect(streamCalls()).toHaveLength(0);
	expect(view.queryByRole('status')).toBeNull();
	expect(view.queryByText('Xで投稿を開く')).toBeNull();
});

test('quoted video playback failure links to the quoted post identity', async () => {
	const response = data();
	response.post.quote = { id: '9876543210', url: 'https://x.com/bob/status/9876543210', text: 'quoted body', author: { name: 'Bob', screenName: 'bob' }, images: [], videos: [videoDescriptor('/invalid-capability')], hasVideo: true };
	const view = card(response);
	const button = must(await waitFor(() => view.container.querySelector<HTMLButtonElement>('[data-fx-video-target="quote"] [data-fx-video-play]')));
	await fireEvent.click(button);
	const quoteVideo = view.container.querySelector('[data-fx-video-target="quote"]');
	await waitFor(() => expect(quoteVideo?.querySelector('[role="status"]')?.textContent).toContain('動画を読み込めませんでした'));
	expect(quoteVideo?.querySelector('a[href="https://x.com/i/status/9876543210"]')?.textContent).toBe('Xで引用投稿を開く');
	expect(quoteVideo?.querySelector('a[href="https://x.com/i/status/1234567890"]')).toBeNull();
});

test.each([
	{ state: 'ready', target: 'main' }, { state: 'ready', target: 'quote' },
	{ state: 'stale', target: 'main' }, { state: 'stale', target: 'quote' },
] as const)('legacy $state $target video preserves the public post as a non-playable copy', async ({ state, target }) => {
	const response = data();
	response.state = state;
	response.post.videos = [];
	response.post.video = { provider: 'external' };
	response.post.quote = { id: '9876543210', url: 'https://x.com/bob/status/9876543210', text: 'quoted public body', author: { name: 'Bob', screenName: 'bob' }, images: [], hasVideo: true, videos: [] };
	const legacy = { provider: 'youtube', providerVideoId: 'abcdefghijk', posterUrl: `/api/plugin/fxtwitter-preview/media/1234567890/${target === 'main' ? 'poster' : 'quote-poster'}/0?noteId=note-1`, posterExpiresAt: '2026-11-01T00:00:00Z', durationMs: 1000, embedToken: 'deprecated-token', embedExpiresAt: '2026-11-01T00:00:00Z' };
	const videoPost = target === 'main' ? response.post : response.post.quote;
	Object.assign(videoPost, { video: legacy });
	const imagePost = target === 'main' ? response.post.quote : response.post;
	imagePost.images = [{ url: `/api/plugin/fxtwitter-preview/media/1234567890/${target === 'main' ? 'quote-image' : 'image'}/0?noteId=note-1`, alt: 'retained image' }];
	const original = JSON.stringify(response);
	Object.freeze(legacy); Object.freeze(response.post.quote); Object.freeze(response.post); Object.freeze(response);
	api.mockResolvedValueOnce(response);
	const pending = loadPreview(input, context, new AbortController().signal);
	await expect(pending).resolves.toMatchObject({ state });
	const normalized = await pending;
	expect(normalized.state).toBe(state);
	expect(normalized.post?.text).toBe('public body');
	expect(normalized.post?.url).toBe('https://x.com/alice/status/1234567890');
	expect(normalized.post?.quote?.text).toBe('quoted public body');
	expect(normalized.post?.quote?.url).toBe('https://x.com/bob/status/9876543210');
	const video = target === 'main' ? normalized.post?.video : normalized.post?.quote?.video;
	expect(video).toEqual({ provider: 'external', posterUrl: legacy.posterUrl, posterExpiresAt: '2026-11-01T00:00:00Z', durationMs: 1000 });
	expect(video).not.toBe(legacy);
	expect(normalized.post).not.toBe(response.post);
	expect(normalized.post?.quote).not.toBe(response.post.quote);
	expect(JSON.stringify(response)).toBe(original);
	const view = card(normalized);
	await waitFor(() => expect(view.container.querySelector('img[alt="retained image"]')).toBeTruthy());
	expect(view.getByText('public body')).toBeTruthy();
	expect(view.getByText('quoted public body')).toBeTruthy();
	expect(view.container.querySelector('a[href="https://x.com/i/status/1234567890"]')).toBeNull();
	expect(view.container.querySelector('a[href="https://x.com/i/status/9876543210"]')).toBeNull();
	const playButton = await waitFor(() => {
		const button = view.container.querySelector<HTMLButtonElement>(`[data-fx-video-target="${target}"] [data-fx-video-play]`);
		expect(button).not.toBeNull();
		expect(button?.disabled).toBe(true);
		return button;
	});
	expect(playButton).not.toBeNull();
	expect(streamCalls()).toHaveLength(0);
	expect(viewer).not.toHaveBeenCalled();
	expect(view.container.querySelector('iframe')).toBeNull();
});

test.each(['unavailable', 'disabled', 'pending'] as const)('legacy %s response never revives its body', async state => {
	const response = data();
	response.post.videos = [];
	Object.assign(response.post, { video: { provider: 'youtube', providerVideoId: 'abcdefghijk' } });
	const original = JSON.stringify(response);
	api.mockResolvedValue({ ...response, state, body: 'private audit body' });
	if (state === 'pending') vi.useFakeTimers();
	const pending = loadPreview(input, context, new AbortController().signal);
	if (state === 'pending') await vi.runAllTimersAsync();
	const normalized = await pending;
	expect(normalized).toEqual({ state });
	expect(JSON.stringify(response)).toBe(original);
	const view = card(normalized);
	expect(view.container.textContent).not.toContain('public body');
	expect(view.container.textContent).not.toContain('private audit body');
	expect(view.container.querySelector('iframe,img')).toBeNull();
	expect(media).not.toHaveBeenCalled();
});

test.each([
	{ provider: 'unknown', providerVideoId: 'abcdefghijk' },
	{ provider: 'youtube' },
	{ provider: 'youtube', providerVideoId: '' },
	{ provider: 'youtube', providerVideoId: 123 },
	{ provider: 'youtube', providerVideoId: 'abcdefghijk', durationMs: 'invalid' },
	{ provider: 'external', providerVideoId: 'abcdefghijk' },
])('legacy compatibility keeps unrelated malformed video strict: %j', async video => {
	const response = data(); Object.assign(response.post, { video }); api.mockResolvedValue(response);
	await expect(loadPreview(input, context, new AbortController().signal)).resolves.toMatchObject({ state: 'unavailable', error: 'invalid-response' });
});

test.each([
	{ failure: 'rejected', kind: 'image' }, { failure: 'http', kind: 'image' }, { failure: 'mime', kind: 'image' }, { failure: 'blob', kind: 'image' },
	{ failure: 'rejected', kind: 'avatar' }, { failure: 'http', kind: 'avatar' }, { failure: 'mime', kind: 'avatar' }, { failure: 'blob', kind: 'avatar' },
] as const)('expected media $kind $failure failure is visible with body and source fallback', async ({ failure, kind }) => {
	if (kind === 'image') {
		if (failure === 'rejected') publicImageResponse = () => Promise.reject(new Error('fetch failed'));
		if (failure === 'http') publicImageResponse = () => new Response('', { status: 503 });
		if (failure === 'mime') publicImageResponse = () => new Response('bad', { status: 200, headers: { 'Content-Type': 'text/html', 'Content-Length': '3' } });
		if (failure === 'blob') publicImageResponse = () => new Response(new ReadableStream<Uint8Array>({ start(controller) { controller.error(new Error('blob failed')); } }), { headers: { 'Content-Type': 'image/png', 'Content-Length': '3' } });
	} else {
		if (failure === 'rejected') media.mockRejectedValue(new Error('fetch failed'));
		if (failure === 'http') media.mockResolvedValue(new Response('', { status: 503 }));
		if (failure === 'mime') media.mockResolvedValue(new Response(new Blob(['unsafe'], { type: 'text/html' }), { headers: { 'Content-Type': 'text/html' } }));
		if (failure === 'blob') media.mockResolvedValue({ ok: true, headers: new Headers({ 'Content-Type': 'image/png' }), blob: async () => { throw new Error('blob failed'); } });
	}
	const response = data();
	response.post.video = { provider: 'external' };
	if (kind === 'image') response.post.images = [{ url: '/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=note-1' }];
	if (kind === 'avatar') response.post.author.avatarUrl = '/api/plugin/fxtwitter-preview/media/1234567890/avatar/0?noteId=note-1';
	const view = card(response);
	await waitFor(() => expect(view.getByText(/^メディアを読み込めませんでした。/)).toBeTruthy());
	expect(view.getByText('public body')).toBeTruthy();
	expect(view.container.querySelector('a[href="https://x.com/i/status/1234567890"]')).toBeTruthy();
	expect(view.container.querySelector('a[href="https://x.com/i/status/1234567890"]')?.getAttribute('rel')).toBe('nofollow noopener noreferrer');
	expect(view.container.querySelector('img,iframe')).toBeNull();
	expect(URL.createObjectURL).not.toHaveBeenCalled();
});

test('quoted image failure links only to the quoted post', async () => {
	publicImageResponse = () => Promise.reject(new Error('fetch failed'));
	const response = data();
	response.post.quote = { id: '9876543210', url: 'https://x.com/bob/status/9876543210', text: 'quoted body', author: { name: 'Bob', screenName: 'bob' }, images: [{ url: '/api/plugin/fxtwitter-preview/media/1234567890/quote-image/0?noteId=note-1' }], hasVideo: false };
	const view = card(response);
	await waitFor(() => expect(view.getByText('メディアを読み込めませんでした。通信または容量上限を確認して再試行してください。')).toBeTruthy());
	expect(view.container.querySelector('a[href="https://x.com/i/status/9876543210"]')).toBeTruthy();
	expect(view.container.querySelector('a[href="https://x.com/i/status/1234567890"]')).toBeNull();
});

test.each(['inactive', 'source', 'session'] as const)('late media failure after %s cannot publish an old error', async change => {
	let reject!: (reason: Error) => void;
	publicImageResponse = () => new Promise((_resolve, fail) => { reject = fail; });
	const response = data(); response.post.images = [{ url: '/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=note-1' }];
	const view = card(response);
	await waitFor(() => expect(publicFetchCalls()).toHaveLength(1));
	const signal = publicFetchCalls()[0][1]?.signal as AbortSignal;
	if (change === 'inactive') await view.rerender({ context: { ...context, active: false } });
	if (change === 'source') await view.rerender({ data: { state: 'ready', post: { ...response.post, images: [], video: undefined } }, context: { ...context, source: { kind: 'note', noteId: 'note-2' } } });
	if (change === 'session') initApi(api as PluginHost['api'], media as PluginHost['fetch'], viewer);
	await nextTick();
	expect(signal.aborted).toBe(true);
	reject(new Error('late fetch failure'));
	// Drain the rejected fetch and resource-bundle promises before asserting absence.
	await new Promise(resolve => { window.setTimeout(resolve); }); await nextTick();
	expect(view.queryByRole('status')).toBeNull();
	expect(view.container.querySelector('img')).toBeNull();
	expect(view.queryByText('Xで投稿を開く')).toBeNull();
	expect(view.queryByText('Xで引用投稿を開く')).toBeNull();
	expect(URL.createObjectURL).not.toHaveBeenCalled();
});
test('cached Blob load settling after abort cannot publish a URL', async () => {
	let finish!: () => void;
	publicImageResponse = () => new Response(new ReadableStream<Uint8Array>({ start(controller) {
		finish = () => { controller.enqueue(new TextEncoder().encode('png')); controller.close(); };
	} }), { headers: { 'Content-Type': 'image/png', 'Content-Length': '3' } });
	const response = data(); response.post.images = [{ url: '/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=note-1' }];
	const view = card(response); await waitFor(() => expect(finish).toBeTypeOf('function'));
	await view.rerender({ context: { ...context, active: false } }); finish();
	await nextTick(); await nextTick(); expect(URL.createObjectURL).not.toHaveBeenCalled(); expect(view.container.querySelector('img')).toBeNull();
});
test('moderator page accurately labels normalized body and retention semantics', async () => {
	api.mockImplementation(async path => {
		if (path.endsWith('admin/settings/get')) return { revision: 1, globalPerHour: 300 };
		if (path.endsWith('admin/audit/list')) return { items: [{ id: 1, postId: '1234567890', body: 'normalized body', bodyFormat: 'normalized_text_v1', contentHash: 'hash', observedAt: '2026-10-31' }] };
		return [];
	});
	const view = render(AdminPage, { global: globals });
	expect(view.getByText(/再取得間隔は保存期限ではありません/)).toBeTruthy();
	expect(view.container.textContent).toContain('既定の0は無期限');
	const inputID = must(view.container.querySelector('input[pattern]'));
	await fireEvent.update(inputID, '1234567890');
	const button = must(view.getAllByRole('button').find(value => value.textContent.includes('スナップショットを表示')));
	await fireEvent.click(button);
	await waitFor(() => expect(view.getByText('normalized body')).toBeTruthy());
	expect(view.queryByText('正規化済みテキスト (normalized_text_v1)')).toBeTruthy();
});

test('Fx admin shows this hour\'s fetches, what was lent and the pause to moderators', async () => {
	api.mockImplementation(async path => {
		if (path.endsWith('/admin/status')) {
			return {
				canManageRateLimits: false,
				usage: { hourStart: '2026-12-11T12:00:00Z', globalUsed: 12, globalPerHour: 300, reservePerHour: 100, lent: { other: 2, 'x-mirror': 7 }, pause: { until: '2026-12-11T12:30:00Z', reportedBy: 'x-mirror' } },
			};
		}
		return [];
	});
	const view = render(AdminPage, { global: globals });
	await waitFor(() => expect(view.container.querySelector('[data-testid="fx-usage"]')).toBeTruthy());
	const text = must(view.container.querySelector('[data-testid="fx-usage"]')).textContent;
	expect(text).toContain('12 / 300 回');
	expect(text).toContain('100 回を取っておき');
	expect(text.indexOf('x-mirror に 7 回')).toBeLessThan(text.indexOf('other に 2 回'));
	expect(text).toContain('x-mirror の報告で');
	expect(text).not.toContain('取得は止まっていません');
});

test('Fx admin says when nothing was lent and fetching runs', async () => {
	api.mockImplementation(async path => {
		if (path.endsWith('/admin/status')) return { canManageRateLimits: false, usage: { hourStart: '', globalUsed: 0, globalPerHour: 300, reservePerHour: 100, lent: {} } };
		return [];
	});
	const view = render(AdminPage, { global: globals });
	await waitFor(() => expect(view.container.querySelector('[data-testid="fx-usage"]')).toBeTruthy());
	const text = must(view.container.querySelector('[data-testid="fx-usage"]')).textContent;
	expect(text).toContain('他のプラグインへは貸していません');
	expect(text).toContain('取得は止まっていません');
});

test('Fx admin settings leave role policy editing to admin/roles', async () => {
	api.mockImplementation(async path => {
		if (path.endsWith('/admin/status')) return { canManageRateLimits: true };
		if (path.endsWith('/admin/rate-limit-settings')) return { revision: 1, globalPerHour: 300, updatedAt: '' };
		return [];
	});
	const view = render(AdminPage, { global: globals });
	await waitFor(() => expect(view.container.querySelector('form')).toBeTruthy());
	expect(view.queryByText('ロール別上限')).toBeNull();
	expect(api.mock.calls.some(call => call[0] === 'admin/roles/list')).toBe(false);
	await fireEvent.submit(must(view.container.querySelector('form')));
	await waitFor(() => expect(api.mock.calls.some(call => call[0].endsWith('/admin/rate-limit-settings/update'))).toBe(true));
	const update = api.mock.calls.find(call => call[0].endsWith('/admin/rate-limit-settings/update'));
	expect(update?.[1]).not.toHaveProperty('roleLimits');
});

test.each(['moderator', 'settings-error'])('audit UI remains usable with %s independently of administrator settings', async mode => {
	api.mockImplementation(async path => {
		if (path.endsWith('/admin/status')) {
			if (mode === 'settings-error') throw new Error('settings status unavailable');
			return { canManageRateLimits: false };
		}
		if (path.endsWith('/admin/audit/list')) return { items: [{ id: 1, body: 'moderator audit', bodyFormat: 'normalized_text_v1', observedAt: '2026-10-31', contentHash: 'hash' }] };
		throw new Error(`unexpected administrator call ${path}`);
	});
	const view = render(AdminPage, { global: globals });
	await fireEvent.update(must(view.container.querySelector('input[pattern]')), '1234567890');
	await fireEvent.click(must(view.getAllByRole('button').find(value => value.textContent.includes('スナップショットを表示'))));
	await waitFor(() => expect(view.getByText('moderator audit')).toBeTruthy());
	expect(view.container.querySelector('form')).toBeNull();
	if (mode === 'settings-error') expect(view.queryByText('settings status unavailable')).toBeTruthy();
	expect(api.mock.calls.some(call => call[0] === 'admin/roles/list' || call[0].endsWith('/admin/rate-limit-settings'))).toBe(false);
	expect(api.mock.calls.some(call => call[0].endsWith('/admin/rate-limit-settings/update'))).toBe(false);
});

test.each(['pending', 'rejected', 'invalid'] as const)('administrator form stays closed while settings are %s', async state => {
	let finish!: (value: unknown) => void;
	api.mockImplementation(async path => {
		if (path.endsWith('/admin/status')) return { canManageRateLimits: true };
		if (path.endsWith('/admin/rate-limit-settings')) {
			if (state === 'pending') return new Promise(resolve => { finish = resolve; });
			if (state === 'rejected') throw new Error('settings unavailable');
			return { revision: 0, globalPerHour: 300 };
		}
		throw new Error(`unexpected administrator call ${path}`);
	});
	const view = render(AdminPage, { global: globals });
	await waitFor(() => expect(api.mock.calls.some(call => call[0].endsWith('/admin/rate-limit-settings'))).toBe(true));
	expect(view.container.querySelector('form')).toBeNull();
	if (state === 'pending') {
		finish({ revision: 1, globalPerHour: 300 });
		await waitFor(() => expect(view.container.querySelector('form')).toBeTruthy());
		await fireEvent.submit(must(view.container.querySelector('form')));
		expect(api.mock.calls.filter(call => call[0].endsWith('/admin/rate-limit-settings/update'))).toHaveLength(1);
	} else {
		await waitFor(() => expect(view.queryByText(state === 'rejected' ? 'settings unavailable' : '設定を取得できませんでした。')).toBeTruthy());
		expect(view.container.querySelector('form')).toBeNull();
		expect(api.mock.calls.some(call => call[0].endsWith('/admin/rate-limit-settings/update'))).toBe(false);
	}
});

test.each([{ revealed: false }, { active: false }, { inViewport: false }, { source: null }])('populated media cannot start work in gated context %j', async patch => {
	const response = data();
	response.post.author.avatarUrl = '/api/plugin/fxtwitter-preview/media/1234567890/avatar/0?noteId=note-1';
	response.post.images = [{ url: '/api/plugin/fxtwitter-preview/media/1234567890/image/0?noteId=note-1' }];
	card(response, { ...context, ...patch }); await nextTick(); await nextTick();
	expect(media).not.toHaveBeenCalled(); expect(api).not.toHaveBeenCalled(); expect(URL.createObjectURL).not.toHaveBeenCalled();
});
test('current coordinator KeepAlive deactivation disposes ready media without creating an iframe', async () => {
	const response = data();
	response.post.author.avatarUrl = '/api/plugin/fxtwitter-preview/media/1234567890/avatar/0?noteId=note-1';
	api.mockImplementation(async (path, params) => {
		if (path.endsWith('/capabilities')) return { externalFetchEnabled: true };
		if (path.endsWith('/preview')) return response;
		if (path.endsWith('/media/video-stream')) return { url: streamUrl(params) };
		if (path.endsWith('/media/prepare')) {
			const isVideo = params.kind === 'video';
			return {
				url: `/api/plugin/fxtwitter-preview/public-media/0123456789abcdef0123456789abcdef.${isVideo ? 'mp4' : 'png'}`,
				contentType: isVideo ? 'video/mp4' : 'image/png',
				expiresAt: '2026-11-14T00:10:00Z',
				size: 3,
			};
		}
		throw new Error(`unexpected ${path}`);
	});
	await register();
	const shown = ref(true);
	// This independent wrapper exercises the real coordinator's KeepAlive lifecycle.
	// eslint-disable-next-line vue/one-component-per-file
	const Wrapper = defineComponent({ components: { MkPluginUrlPreview }, setup: () => ({ shown, context, input }), template: '<KeepAlive><MkPluginUrlPreview v-if="shown" :url="input.href" :detail="true" :revealed="true" :source="context.source"/></KeepAlive>' });
	const view = render(Wrapper, { global: globals });
	await waitFor(() => expect(view.container.querySelector('img')).toBeTruthy());
	await waitFor(() => expect(view.container.querySelector('[data-fx-video-play]')).toBeTruthy());
	await fireEvent.click(must(view.container.querySelector('[data-fx-video-play]')));
	await waitFor(() => expect(viewer).toHaveBeenCalledTimes(1));
	shown.value = false; await nextTick();
	expect(URL.revokeObjectURL).toHaveBeenCalled();
	shown.value = true; await nextTick();
	await waitFor(() => expect(view.container.querySelector('img')).toBeTruthy());
	expect(view.container.querySelector('iframe')).toBeNull();
	expect(api.mock.calls.filter(call => call[0].endsWith('/preview'))).toHaveLength(1);
});

test.each(['bad\u0000tag', 'bad\u001ftag', 'bad\u007ftag', 'bad tag'])('normalization rejects control/whitespace hashtag %j', async tag => {
	const response = data(); response.post.text = '#tag';
	response.post.textEntities = [{ kind: 'hashtag', start: 0, end: 4, display: '#tag', tag }];
	api.mockResolvedValue(response);
	await expect(loadPreview(input, context, new AbortController().signal)).resolves.toEqual({ state: 'unavailable', postId: '1234567890', error: 'invalid-response' });
});
test('normalization keeps safe rich text and rejects unsafe links', async () => {
	const response = data(); response.post.text = '@alice #tag';
	response.post.textEntities = [{ kind: 'mention', start: 0, end: 6, display: '@alice', href: 'https://x.com/alice' }, { kind: 'hashtag', start: 7, end: 11, display: '#tag', tag: 'tag' }];
	api.mockResolvedValue(response);
	const normalized = await loadPreview(input, context, new AbortController().signal);
	expect(normalized.post?.textEntities).toEqual(response.post.textEntities);
	response.post.textEntities[0].href = 'javascript:alert(1)';
	await expect(loadPreview(input, context, new AbortController().signal)).resolves.toMatchObject({ state: 'unavailable', error: 'invalid-response' });
});

test.each([
	'/api/plugin/fxtwitter-preview/media/video/1234567890/main/0/extra?noteId=note-1&token=x',
	'/api/plugin/fxtwitter-preview/media/video/1234567890/main/0?noteId=note-1&token=',
])('malformed playback path is rejected before preparing bytes: %s', async playbackUrl => {
	const response = data(); response.post.videos = [videoDescriptor(playbackUrl)];
	const view = card(response);
	await fireEvent.click(must(await view.findByRole('button', { name: '動画を再生' })));
	await waitFor(() => expect(view.getByRole('status').textContent).toContain('動画を読み込めませんでした'));
	expect(streamCalls()).toHaveLength(0);
});

// カードの応答のコミュニティノートと言語を、そのまま画面へ渡す (#145)。壊れたノートだけを落とす。
test('the community note and the language reach the card', async () => {
	const note = { text: 'Context: https://example.test/a', entities: [{ kind: 'url', start: 9, end: 31, href: 'https://example.test/a', display: 'https://example.test/a' }] };
	api.mockResolvedValueOnce({ ...data(), post: { ...data().post, lang: 'en', communityNote: note } });
	await expect(loadPreview(input, context, new AbortController().signal)).resolves.toMatchObject({ post: { lang: 'en', communityNote: note } });
	api.mockResolvedValueOnce({ ...data(), post: { ...data().post, communityNote: { text: 'x', entities: [{ kind: 'url', start: 0, end: 99, href: 'https://example.test/a', display: 'x' }] } } });
	const broken = await loadPreview(input, context, new AbortController().signal);
	expect(broken.post?.text).toBe('public body');
	expect(broken.post?.communityNote).toBeUndefined();
	api.mockResolvedValueOnce({ ...data(), post: { ...data().post, communityNote: { text: '  ' } } });
	expect((await loadPreview(input, context, new AbortController().signal)).post?.communityNote).toBeUndefined();
});
