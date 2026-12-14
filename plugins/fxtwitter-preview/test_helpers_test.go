// SPDX-FileCopyrightText: syuilo and misskey-project
// SPDX-License-Identifier: AGPL-3.0-only

package fxtwitterpreview

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
)

// testHosts stand in for X's image and video hosts in tests.
var testHosts = xmedia.Hosts{Image: "media.example", Video: "video.example"}

// withTestHosts adds the media hosts that loadConfig requires while external
// fetching is on.
func withTestHosts(cfg map[string]any) map[string]any {
	out := map[string]any{"mediaImageHost": testHosts.Image, "mediaVideoHost": testHosts.Video}
	for k, v := range cfg {
		out[k] = v
	}
	return out
}

func testConfig() config {
	return config{
		Media:                    testHosts,
		ExternalFetchEnabled:     true,
		RefetchInterval:          time.Hour,
		RequestTimeout:           time.Second,
		MaxResponseBytes:         1024,
		AuthenticatedBudget:      100,
		AuthenticatedDailyBudget: 600,
		GlobalBudget:             300,
		VideoPlaybackMode:        "officialEmbed",
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
