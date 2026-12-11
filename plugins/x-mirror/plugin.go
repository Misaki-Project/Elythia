// Package xmirror mirrors posts of subscribed X accounts read-only.
//
// Xへの操作は一切しない。取得はfxtwitter-previewの取得枠を借りて行い、
// 連合にも出さない(リアクションはこのプラグインの表にだけ残る)。
package xmirror

import "github.com/elythia-network/elythia/plugin"

// Plugin is the x-mirror plugin definition.
var Plugin = plugin.Definition{
	Name:       "x-mirror",
	Version:    "0.1.0",
	APIVersion: plugin.APIVersion,
	Migrations: migrations,
	Routes:     routes,
	Jobs:       jobs,
}

var migrations = []plugin.Migration{{Version: 1, SQL: `
	CREATE TABLE xm_settings (
		singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
		mode text NOT NULL CHECK (mode IN ('approval', 'open')),
		max_accounts integer NOT NULL CHECK (max_accounts BETWEEN 0 AND 100000),
		online_window_minutes integer NOT NULL CHECK (online_window_minutes BETWEEN 1 AND 1440),
		active_window_hours integer NOT NULL CHECK (active_window_hours BETWEEN 1 AND 720),
		tiers jsonb NOT NULL,
		updated_at timestamptz NOT NULL,
		updated_by text
	);

	CREATE TABLE xm_account (
		handle text PRIMARY KEY CHECK (handle ~ '^[a-z0-9_]{1,15}$'),
		status text NOT NULL CHECK (status IN ('pending', 'approved', 'rejected')),
		display_name text,
		avatar_url text,
		requested_by text NOT NULL,
		created_at timestamptz NOT NULL,
		reviewed_at timestamptz,
		reviewed_by text,
		last_polled_at timestamptz,
		catchup_at timestamptz,
		last_seen_post_id text,
		gap_detected_at timestamptz,
		last_error text
	);

	CREATE TABLE xm_subscription (
		user_id text NOT NULL,
		handle text NOT NULL REFERENCES xm_account(handle) ON DELETE CASCADE,
		created_at timestamptz NOT NULL,
		PRIMARY KEY (user_id, handle)
	);
	CREATE INDEX xm_subscription_handle_idx ON xm_subscription (handle);

	CREATE TABLE xm_activity (
		user_id text PRIMARY KEY,
		last_active_at timestamptz NOT NULL
	);

	CREATE TABLE xm_post (
		post_id text PRIMARY KEY CHECK (post_id ~ '^[0-9]{2,20}$'),
		handle text NOT NULL,
		payload jsonb NOT NULL,
		posted_at timestamptz NOT NULL,
		fetched_at timestamptz NOT NULL,
		reply_to_post_id text,
		quote_post_id text,
		in_timeline boolean NOT NULL,
		-- hidden はモデレーターの非表示。取り直しても上書きしない(SavePost は state を変えない)。
		state text NOT NULL DEFAULT 'visible' CHECK (state IN ('visible', 'deleted', 'hidden')),
		deleted_at timestamptz,
		hidden_at timestamptz,
		hidden_by text,
		-- moderator: ポストごとの非表示。block: アカウントの取得を止めたときにまとめて隠した分。
		hidden_reason text CHECK (hidden_reason IN ('moderator', 'block'))
	);
	CREATE INDEX xm_post_timeline_idx ON xm_post (handle, posted_at DESC) WHERE in_timeline;
	CREATE INDEX xm_post_all_idx ON xm_post (posted_at DESC) WHERE in_timeline;

	CREATE TABLE xm_reaction (
		post_id text NOT NULL REFERENCES xm_post(post_id) ON DELETE CASCADE,
		user_id text NOT NULL,
		reaction text NOT NULL,
		created_at timestamptz NOT NULL,
		PRIMARY KEY (post_id, user_id)
	);

	CREATE TABLE xm_local_quote (
		note_id text PRIMARY KEY,
		post_id text NOT NULL REFERENCES xm_post(post_id) ON DELETE CASCADE,
		user_id text NOT NULL,
		kind text NOT NULL CHECK (kind IN ('renote', 'quote')),
		created_at timestamptz NOT NULL
	);
	CREATE INDEX xm_local_quote_post_idx ON xm_local_quote (post_id, created_at DESC);

	CREATE TABLE xm_budget (
		scope text NOT NULL,
		bucket_start timestamptz NOT NULL,
		count integer NOT NULL CHECK (count >= 0),
		PRIMARY KEY (scope, bucket_start)
	);
`}, {Version: 2, SQL: `
	-- X側の返信の一覧を最後に取りに行った時刻。取り直しの間隔を守るために使う。
	CREATE TABLE xm_conversation (
		post_id text PRIMARY KEY CHECK (post_id ~ '^[0-9]{2,20}$'),
		fetched_at timestamptz NOT NULL,
		last_error text
	);
	CREATE INDEX xm_post_reply_idx ON xm_post (reply_to_post_id) WHERE reply_to_post_id IS NOT NULL;
	CREATE INDEX xm_post_quote_idx ON xm_post (quote_post_id) WHERE quote_post_id IS NOT NULL;
`}, {Version: 3, SQL: `
	-- Xのプロフィール。取れなかったときも前の中身は残し、結果だけを書く。
	CREATE TABLE xm_profile (
		handle text PRIMARY KEY CHECK (handle ~ '^[a-z0-9_]{1,15}$'),
		payload jsonb,
		state text NOT NULL CHECK (state IN ('ok', 'not_found')),
		fetched_at timestamptz NOT NULL,
		last_error text
	);
	-- プロフィールの3つの一覧(ポスト / 返信を含む / メディア)を最後に取りに行った時刻。
	CREATE TABLE xm_profile_feed (
		handle text NOT NULL CHECK (handle ~ '^[a-z0-9_]{1,15}$'),
		feed text NOT NULL CHECK (feed IN ('posts', 'replies', 'media')),
		fetched_at timestamptz NOT NULL,
		last_error text,
		PRIMARY KEY (handle, feed)
	);
	CREATE INDEX xm_post_handle_idx ON xm_post (handle, posted_at DESC);
`}, {Version: 4, SQL: `
	-- モデレーターが取得を止めたXアカウント。投稿もプロフィールも取りに行かず、保存もしない。
	CREATE TABLE xm_block (
		handle text PRIMARY KEY CHECK (handle ~ '^[a-z0-9_]{1,15}$'),
		reason text NOT NULL DEFAULT '',
		blocked_by text NOT NULL,
		blocked_at timestamptz NOT NULL
	);
`}}
