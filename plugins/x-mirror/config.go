package xmirror

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/elythia-network/elythia/plugin"

	"github.com/Misaki-Project/Elythia/plugins/fxtwitter-preview/xmedia"
)

// config holds operator settings from the configuration file. 利用者の数や
// 更新間隔のように運営中に変えるものは、管理画面の settings に置く。
type config struct {
	ExternalFetchEnabled bool
	FeedURLTemplate      string
	StatusEndpoint       string
	ConversationEndpoint string
	ProfileEndpoint      string
	FeedPerHour          int
	TreePerHour          int
	RequestTimeout       time.Duration
	MaxResponseBytes     int
	MediaMaxBytes        int
	PollAccountsPerRun   int
	NewPostsPerPoll      int
	Lender               string
	// DeletedRetention is how long the content of a post deleted on X is kept for
	// moderators (#74)。0 なら、削除と分かった後の最初のジョブで消す。
	DeletedRetention time.Duration
	// Media are the hosts of X's images and videos (設定ファイルの mediaImageHost /
	// mediaVideoHost)。ここに無いホストの画像と動画は、保存も中継もしない。
	Media xmedia.Hosts
	// MediaProxy is the proxy that X's images and videos are fetched through.
	// nil なら直接取りに行く。
	MediaProxy *url.URL
	// XAPI is how the X API is used as a source (xapi.go)。Bearer token が無ければ
	// 使わず、FxTwitter だけで取る。
	XAPI xapiConfig
}

// xapiConfig is the X API part of the configuration.
type xapiConfig struct {
	BearerToken  string
	Mode         string // fallback (FxTwitter が失敗したとき) か primary (先に使う)
	MonthlyReads int    // 1か月に読むポストとアカウントの数の上限 (UTC の月)
	Endpoint     string
}

// enabled reports whether the X API is configured.
func (c xapiConfig) enabled() bool { return c.BearerToken != "" }

type rawConfig struct {
	ExternalFetchEnabled  bool   `json:"externalFetchEnabled"`
	FeedURLTemplate       string `json:"feedURLTemplate"`
	FeedPerHour           int    `json:"feedPerHour"`
	TreePerHour           int    `json:"treePerHour"`
	RequestTimeoutSeconds int    `json:"requestTimeoutSeconds"`
	MaxResponseBytes      int    `json:"maxResponseBytes"`
	MediaMaxBytes         int    `json:"mediaMaxBytes"`
	PollAccountsPerRun    int    `json:"pollAccountsPerRun"`
	NewPostsPerPoll       int    `json:"newPostsPerPoll"`
	DeletedRetentionDays  int    `json:"deletedRetentionDays"`
	MediaProxy            string `json:"mediaProxy"`
	MediaImageHost        string `json:"mediaImageHost"`
	MediaVideoHost        string `json:"mediaVideoHost"`
	XAPIBearerToken       string `json:"xApiBearerToken"`
	XAPIMode              string `json:"xApiMode"`
	XAPIMonthlyReads      int    `json:"xApiMonthlyReads"`
}

const (
	defaultFeedURLTemplate = "https://fxtwitter.com/{handle}/feed.xml"
	statusEndpoint         = "https://api.fxtwitter.com/2/status/"
	conversationEndpoint   = "https://api.fxtwitter.com/2/conversation/"
	profileEndpoint        = "https://api.fxtwitter.com/2/profile/"
	lenderPlugin           = "fxtwitter-preview"
	xapiEndpoint           = "https://api.x.com"
)

func loadConfig(ctx plugin.Context) (config, error) {
	raw := rawConfig{
		FeedURLTemplate:       defaultFeedURLTemplate,
		FeedPerHour:           120,
		TreePerHour:           30,
		RequestTimeoutSeconds: 10,
		MaxResponseBytes:      1 << 20,
		MediaMaxBytes:         10 << 20,
		PollAccountsPerRun:    5,
		NewPostsPerPoll:       10,
		DeletedRetentionDays:  7,
		XAPIMode:              "fallback",
		XAPIMonthlyReads:      10000,
	}
	if err := ctx.Config().Unmarshal(&raw); err != nil {
		return config{}, fmt.Errorf("decode configuration: %w", err)
	}
	if !strings.HasPrefix(raw.FeedURLTemplate, "https://") || strings.Count(raw.FeedURLTemplate, "{handle}") != 1 {
		return config{}, errors.New("feedURLTemplate must be an https URL containing {handle} once")
	}
	checks := []struct {
		name     string
		value    int
		min, max int
	}{
		{"feedPerHour", raw.FeedPerHour, 1, 10000},
		{"treePerHour", raw.TreePerHour, 0, 10000},
		{"requestTimeoutSeconds", raw.RequestTimeoutSeconds, 1, 30},
		{"maxResponseBytes", raw.MaxResponseBytes, 1024, 4 << 20},
		{"mediaMaxBytes", raw.MediaMaxBytes, 1024, 50 << 20},
		{"pollAccountsPerRun", raw.PollAccountsPerRun, 1, 100},
		{"newPostsPerPoll", raw.NewPostsPerPoll, 1, 50},
		{"deletedRetentionDays", raw.DeletedRetentionDays, 0, 365},
		{"xApiMonthlyReads", raw.XAPIMonthlyReads, 1, 10_000_000},
	}
	for _, c := range checks {
		if c.value < c.min || c.value > c.max {
			return config{}, fmt.Errorf("%s must be between %d and %d", c.name, c.min, c.max)
		}
	}
	proxy, err := xmedia.ParseProxy(raw.MediaProxy)
	if err != nil {
		return config{}, err
	}
	hosts, err := xmedia.ParseHosts(raw.MediaImageHost, raw.MediaVideoHost, raw.ExternalFetchEnabled)
	if err != nil {
		return config{}, err
	}
	if raw.XAPIMode != "fallback" && raw.XAPIMode != "primary" {
		return config{}, errors.New("xApiMode must be fallback or primary")
	}
	token := strings.TrimSpace(raw.XAPIBearerToken)
	if strings.ContainsAny(token, " \t\r\n") {
		return config{}, errors.New("xApiBearerToken must be one token")
	}
	return config{
		ExternalFetchEnabled: raw.ExternalFetchEnabled,
		FeedURLTemplate:      raw.FeedURLTemplate,
		StatusEndpoint:       statusEndpoint,
		ConversationEndpoint: conversationEndpoint,
		ProfileEndpoint:      profileEndpoint,
		FeedPerHour:          raw.FeedPerHour,
		TreePerHour:          raw.TreePerHour,
		RequestTimeout:       time.Duration(raw.RequestTimeoutSeconds) * time.Second,
		MaxResponseBytes:     raw.MaxResponseBytes,
		MediaMaxBytes:        raw.MediaMaxBytes,
		PollAccountsPerRun:   raw.PollAccountsPerRun,
		NewPostsPerPoll:      raw.NewPostsPerPoll,
		DeletedRetention:     time.Duration(raw.DeletedRetentionDays) * 24 * time.Hour,
		Lender:               lenderPlugin,
		Media:                hosts,
		MediaProxy:           proxy,
		XAPI:                 xapiConfig{BearerToken: token, Mode: raw.XAPIMode, MonthlyReads: raw.XAPIMonthlyReads, Endpoint: xapiEndpoint},
	}, nil
}
