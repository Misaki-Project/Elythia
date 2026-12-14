// SPDX-FileCopyrightText: syuilo and misskey-project
// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
)

func decodePublicPostWithVideoIdentity(payload []byte, hosts xmedia.Hosts) (*PublicPost, error) {
	var post PublicPost
	if err := json.Unmarshal(payload, &post); err != nil {
		return nil, err
	}
	var cached cachedVideoPost
	if err := json.Unmarshal(payload, &cached); err == nil {
		applyVideoMediaIdentities(&post, cached.VideoSourcesVersion, cached.VideoSources, hosts)
	} else {
		applyVideoMediaIdentities(&post, 0, privateVideoSources{}, hosts)
	}
	return &post, nil
}

func applyVideoMediaIdentities(post *PublicPost, version int, sources privateVideoSources, hosts xmedia.Hosts) {
	if post == nil {
		return
	}
	for i := range post.Videos {
		post.Videos[i].MediaIdentity = ""
	}
	if post.Video != nil {
		post.Video.MediaIdentity = ""
	}
	if post.Quote != nil {
		for i := range post.Quote.Videos {
			post.Quote.Videos[i].MediaIdentity = ""
		}
		if post.Quote.Video != nil {
			post.Quote.Video.MediaIdentity = ""
		}
	}
	if version != 1 || sources.Version != 1 {
		return
	}
	applyVideoListIdentity(post.Videos, sources.Main, hosts)
	if post.Video != nil && post.Video.Provider == "x" && len(sources.Main) > 0 {
		post.Video.MediaIdentity = videoMediaIdentity(sources.Main[0], hosts)
	}
	if post.Quote == nil {
		return
	}
	applyVideoListIdentity(post.Quote.Videos, sources.Quote, hosts)
	if post.Quote.Video != nil && post.Quote.Video.Provider == "x" && len(sources.Quote) > 0 {
		post.Quote.Video.MediaIdentity = videoMediaIdentity(sources.Quote[0], hosts)
	}
}

func applyVideoListIdentity(videos []PublicVideoMetadata, sources []privateVideoSource, hosts xmedia.Hosts) {
	for i := range videos {
		if videos[i].Provider == "x" && i < len(sources) {
			videos[i].MediaIdentity = videoMediaIdentity(sources[i], hosts)
		}
	}
}

func videoMediaIdentity(source privateVideoSource, hosts xmedia.Hosts) string {
	if source.URL == "" {
		return ""
	}
	u, ok := safeNativeVideoURL(source.URL, hosts)
	if !ok {
		return ""
	}
	sum := sha256.Sum256([]byte(u.String()))
	return hex.EncodeToString(sum[:])
}
