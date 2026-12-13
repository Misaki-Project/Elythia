/*
 * SPDX-FileCopyrightText: Elythia-Network
 * SPDX-License-Identifier: AGPL-3.0-only
 */

// YouTube の動画の ID (11文字の英数字と - _)。これ以外は埋め込みの URL にしない (#89)。
const youTubeVideoIdPattern = /^[A-Za-z0-9_-]{11}$/;

/** Whether the value is a YouTube video ID. */
export function isYouTubeVideoId(value: unknown): value is string {
	return typeof value === 'string' && youTubeVideoIdPattern.test(value);
}

/**
 * The player URL that plays the video at once (#89). クッキーを使わない
 * youtube-nocookie.com の埋め込みにし、押したときだけ開くので自動で再生する。
 * ID でなければ null。
 */
export function youTubeEmbedUrl(videoId: string): string | null {
	if (!isYouTubeVideoId(videoId)) return null;
	return `https://www.youtube-nocookie.com/embed/${videoId}?autoplay=1&rel=0`;
}
