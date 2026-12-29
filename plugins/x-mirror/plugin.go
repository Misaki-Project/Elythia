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
	// Xのポストへのリンクを含むノートを、ポストへの反応として数える (#93)。
	NoteEvents: noteEvents,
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
`}, {Version: 5, SQL: `
	-- Xのアカウントを、変えられるハンドルではなく、変わらないアカウントIDで扱う。
	-- ハンドルは「最後に確かめた名前」として持つだけにする。

	-- ハンドルが今どのIDを指すか。x_user_id が NULL なら、Xに無かった。
	CREATE TABLE xm_handle_lookup (
		handle text PRIMARY KEY CHECK (handle ~ '^[a-z0-9_]{1,15}$'),
		x_user_id text CHECK (x_user_id ~ '^[0-9]{1,20}$'),
		checked_at timestamptz NOT NULL
	);
	-- 保存済みのプロフィールとポストの作者から対応を拾う。新しく確かめた方を採る。
	-- 確かめた時刻は元のままにし、古いものは使う前に確かめ直させる。
	INSERT INTO xm_handle_lookup (handle, x_user_id, checked_at)
	SELECT DISTINCT ON (handle) handle, x_user_id, at FROM (
		SELECT lower(payload->>'screenName') AS handle, payload->>'id' AS x_user_id, fetched_at AS at FROM xm_profile WHERE payload IS NOT NULL
		UNION ALL
		SELECT lower(payload->'author'->>'screenName'), payload->'author'->>'id', fetched_at FROM xm_post
	) found
	WHERE handle ~ '^[a-z0-9_]{1,15}$' AND x_user_id ~ '^[0-9]{1,20}$'
	ORDER BY handle, at DESC;
	INSERT INTO xm_handle_lookup (handle, x_user_id, checked_at)
	SELECT handle, NULL, fetched_at FROM xm_profile WHERE state = 'not_found'
	ON CONFLICT (handle) DO NOTHING;

	-- 購読先のアカウント。
	ALTER TABLE xm_account ADD COLUMN x_user_id text, ADD COLUMN identity_checked_at timestamptz;
	UPDATE xm_account a SET x_user_id = l.x_user_id FROM xm_handle_lookup l WHERE l.handle = a.handle;
	ALTER TABLE xm_subscription ADD COLUMN x_user_id text;
	UPDATE xm_subscription s SET x_user_id = a.x_user_id FROM xm_account a WHERE a.handle = s.handle;
	ALTER TABLE xm_subscription DROP CONSTRAINT xm_subscription_handle_fkey, DROP CONSTRAINT xm_subscription_pkey;
	-- IDの分からないアカウント(一度も取れていない)は引き継げないので、購読ごと落とす。
	-- 購読し直すと、そのときにIDを確かめて入り直す。
	DELETE FROM xm_subscription WHERE x_user_id IS NULL;
	DELETE FROM xm_account WHERE x_user_id IS NULL;
	-- 改名の前と後で別々に購読されていた同じアカウントは、1つにまとめる。
	DELETE FROM xm_subscription s USING xm_subscription d
	WHERE s.user_id = d.user_id AND s.x_user_id = d.x_user_id AND s.ctid > d.ctid;
	DELETE FROM xm_account a USING (
		SELECT ctid, row_number() OVER (
			PARTITION BY x_user_id ORDER BY status = 'approved' DESC, last_polled_at DESC NULLS LAST, created_at
		) AS n FROM xm_account
	) ranked
	WHERE a.ctid = ranked.ctid AND ranked.n > 1;
	ALTER TABLE xm_account DROP CONSTRAINT xm_account_pkey;
	ALTER TABLE xm_account ADD CONSTRAINT xm_account_x_user_id_check CHECK (x_user_id ~ '^[0-9]{1,20}$'), ADD PRIMARY KEY (x_user_id);
	CREATE INDEX xm_account_handle_idx ON xm_account (handle);
	ALTER TABLE xm_subscription DROP COLUMN handle;
	ALTER TABLE xm_subscription ALTER COLUMN x_user_id SET NOT NULL, ADD PRIMARY KEY (user_id, x_user_id),
		ADD FOREIGN KEY (x_user_id) REFERENCES xm_account (x_user_id) ON DELETE CASCADE;
	CREATE INDEX xm_subscription_account_idx ON xm_subscription (x_user_id);

	-- ポストは、どのアカウントの一覧に入るか(リポストでは作者と違う)をIDで持つ。
	-- 作者がその一覧のアカウントなら作者のIDを、違えば(リポスト)対応表から引く。
	ALTER TABLE xm_post ADD COLUMN owner_id text;
	UPDATE xm_post SET owner_id = payload->'author'->>'id'
	WHERE lower(payload->'author'->>'screenName') = handle AND payload->'author'->>'id' ~ '^[0-9]{1,20}$';
	UPDATE xm_post p SET owner_id = l.x_user_id FROM xm_handle_lookup l WHERE p.owner_id IS NULL AND l.handle = p.handle;
	UPDATE xm_post SET owner_id = payload->'author'->>'id' WHERE owner_id IS NULL AND payload->'author'->>'id' ~ '^[0-9]{1,20}$';
	DELETE FROM xm_post WHERE owner_id IS NULL;
	ALTER TABLE xm_post DROP COLUMN handle;
	ALTER TABLE xm_post ALTER COLUMN owner_id SET NOT NULL, ADD CONSTRAINT xm_post_owner_id_check CHECK (owner_id ~ '^[0-9]{1,20}$');
	CREATE INDEX xm_post_timeline_idx ON xm_post (owner_id, posted_at DESC) WHERE in_timeline;
	CREATE INDEX xm_post_owner_idx ON xm_post (owner_id, posted_at DESC);

	-- プロフィール。見つからなかった記録はハンドルの対応表へ移した。
	ALTER TABLE xm_profile ADD COLUMN x_user_id text;
	UPDATE xm_profile SET x_user_id = payload->>'id' WHERE payload->>'id' ~ '^[0-9]{1,20}$';
	DELETE FROM xm_profile WHERE x_user_id IS NULL;
	DELETE FROM xm_profile p USING xm_profile d WHERE p.x_user_id = d.x_user_id AND (p.fetched_at, p.ctid) < (d.fetched_at, d.ctid);
	ALTER TABLE xm_profile DROP CONSTRAINT xm_profile_pkey;
	ALTER TABLE xm_profile ADD CONSTRAINT xm_profile_x_user_id_check CHECK (x_user_id ~ '^[0-9]{1,20}$'), ADD PRIMARY KEY (x_user_id);
	-- 一覧を取りに行った時刻だけなので、作り直す(次に開いたときに取り直す)。
	DROP TABLE xm_profile_feed;
	CREATE TABLE xm_profile_feed (
		x_user_id text NOT NULL CHECK (x_user_id ~ '^[0-9]{1,20}$'),
		feed text NOT NULL CHECK (feed IN ('posts', 'replies', 'media')),
		fetched_at timestamptz NOT NULL,
		last_error text,
		PRIMARY KEY (x_user_id, feed)
	);

	-- 取得の停止もIDで持つ。IDの分からないものはハンドルで止め続け、そのハンドルの
	-- IDが分かったときにIDを付ける。
	ALTER TABLE xm_block ADD COLUMN x_user_id text CHECK (x_user_id ~ '^[0-9]{1,20}$');
	UPDATE xm_block b SET x_user_id = l.x_user_id FROM xm_handle_lookup l WHERE l.handle = b.handle;
	DELETE FROM xm_block b USING xm_block d WHERE b.x_user_id = d.x_user_id AND (b.blocked_at, b.ctid) > (d.blocked_at, d.ctid);
	ALTER TABLE xm_block DROP CONSTRAINT xm_block_pkey;
	CREATE UNIQUE INDEX xm_block_account_idx ON xm_block (x_user_id) WHERE x_user_id IS NOT NULL;
	CREATE UNIQUE INDEX xm_block_handle_idx ON xm_block (handle) WHERE x_user_id IS NULL;
`}, {Version: 6, SQL: `
	-- データを消して取得を止めたとき、モデレーターが隠した行だけは中身を消して残す。
	-- その行に印を付け、再表示の前に取り直す(中身の空の行を表示しない)。
	ALTER TABLE xm_post ADD COLUMN content_purged boolean NOT NULL DEFAULT false;
	-- 印の無かった版で中身を消した行は、消したときの形(作者名・本文・画像が空で、
	-- 数がすべて0)で見分ける。
	UPDATE xm_post SET content_purged = true
	WHERE payload->'author'->>'name' = '' AND payload->>'text' = ''
	  AND payload->'photos' = '[]'::jsonb AND NOT COALESCE((payload->>'hasVideo')::boolean, false)
	  AND payload->'counts' = '{"likes":0,"reposts":0,"replies":0,"quotes":0}'::jsonb;

	-- リポストは、誰が(reposter_id)・どのポストを(post_id)・いつリポストしたかで持つ。
	-- ポストそのものは xm_post に、投稿IDで1行だけ持つ(持ち主は作者)。リポスト自体の
	-- IDは、FxTwitter が返したとき(フィードの「RT @…」の形)だけ持つ。
	CREATE TABLE xm_repost (
		reposter_id text NOT NULL CHECK (reposter_id ~ '^[0-9]{1,20}$'),
		post_id text NOT NULL REFERENCES xm_post (post_id) ON DELETE CASCADE,
		repost_id text CHECK (repost_id ~ '^[0-9]{2,20}$'),
		reposted_at timestamptz NOT NULL,
		fetched_at timestamptz NOT NULL,
		PRIMARY KEY (reposter_id, post_id)
	);
	CREATE INDEX xm_repost_timeline_idx ON xm_repost (reposter_id, reposted_at DESC);
	CREATE INDEX xm_repost_post_idx ON xm_repost (post_id);
	-- これまでは、リポストを、リポストした人のタイムラインのポスト(作者と違う持ち主)
	-- として持っていた。リポストの表へ移し、ポストの持ち主を作者に戻す。リポストした
	-- 時刻は分からないので、ポストの時刻にする。作者も購読先なら、作者のタイムライン
	-- にも入っていたとみなす(作者の巡回で見ていても、持ち主は先に保存した側のままだった)。
	INSERT INTO xm_repost (reposter_id, post_id, reposted_at, fetched_at)
	SELECT owner_id, post_id, posted_at, fetched_at FROM xm_post
	WHERE in_timeline AND payload->'author'->>'id' ~ '^[0-9]{1,20}$' AND owner_id <> payload->'author'->>'id';
	UPDATE xm_post p SET owner_id = p.payload->'author'->>'id',
		in_timeline = EXISTS (SELECT 1 FROM xm_account a WHERE a.x_user_id = p.payload->'author'->>'id')
	WHERE p.post_id IN (SELECT post_id FROM xm_repost);
`}, {Version: 7, SQL: `
	-- ローカルのカスタム絵文字のリアクションは、本体と同じ :name@.: で持つ (#92)。
	-- それより前に :name: で保存した行も揃える (揃えないと、本体のリアクションの部品が
	-- 押せないチップとして描き、押した人の一覧も引けない)。
	UPDATE xm_reaction SET reaction = substr(reaction, 1, length(reaction) - 1) || '@.:'
	WHERE reaction ~ '^:[A-Za-z0-9_+-]{1,64}:$';
`}, {Version: 8, SQL: `
	-- 反応の記録を、ノートとポストの組で1行にする (#102)。1つのノートが2つ以上の
	-- ポストにリンクしていれば、ポストごとに記録する。公開範囲も持ち、数えるのは
	-- パブリック・ホーム・フォロワー限定、一覧は見ている人が見られるものだけにする。
	-- これまでの記録は /renote (パブリック固定) と、パブリック・ホームだけを記録した
	-- ノートの作成の知らせから来たので、パブリックとして引き継ぐ。
	ALTER TABLE xm_local_quote ADD COLUMN visibility text NOT NULL DEFAULT 'public'
		CHECK (visibility IN ('public', 'home', 'followers', 'specified'));
	ALTER TABLE xm_local_quote ALTER COLUMN visibility DROP DEFAULT;
	ALTER TABLE xm_local_quote DROP CONSTRAINT xm_local_quote_pkey;
	ALTER TABLE xm_local_quote ADD PRIMARY KEY (note_id, post_id);
	-- 一覧は新しい順にノートの ID で読む (ID は時刻順)。ノートの削除は note_id で消す。
	DROP INDEX xm_local_quote_post_idx;
	CREATE INDEX xm_local_quote_list_idx ON xm_local_quote (post_id, kind, note_id DESC);
	CREATE INDEX xm_local_quote_note_idx ON xm_local_quote (note_id);
`}, {Version: 9, SQL: `
	-- まだ保存していないポストへのリンクも、反応として記録する。Elythia でリンクを
	-- 共有したポストは、x-mirror で誰も開いていなければ保存されていない。保存した
	-- (詳細を開いた) ときには、それまでの反応が揃っている。
	ALTER TABLE xm_local_quote DROP CONSTRAINT xm_local_quote_post_id_fkey;
	ALTER TABLE xm_local_quote ADD CONSTRAINT xm_local_quote_post_id_check CHECK (post_id ~ '^[0-9]{1,20}$');
`}, {Version: 10, SQL: `
	-- 1時間あたりの取得の上限を管理画面で変えられるようにする。NULL は設定ファイルの値。
	ALTER TABLE xm_settings ADD COLUMN feed_per_hour integer, ADD COLUMN tree_per_hour integer;
`}, {Version: 11, SQL: `
	-- 利用者ごとの購読の履歴 (モデレーションの画面で見る)。アカウントを消しても
	-- 履歴は残すので、外部キーは張らず、そのときのハンドルを一緒に持つ。
	CREATE TABLE xm_subscription_log (
		id bigserial PRIMARY KEY,
		user_id text NOT NULL,
		x_user_id text NOT NULL,
		handle text NOT NULL,
		action text NOT NULL CHECK (action IN ('subscribe', 'unsubscribe', 'approved', 'rejected', 'removed')),
		-- subscribe のときだけ、購読した時点のアカウントの状態 (pending / approved / rejected)。
		status text,
		-- 操作した人。subscribe / unsubscribe は本人、それ以外はモデレーター (自動の承認は auto)。
		actor text NOT NULL,
		at timestamptz NOT NULL
	);
	CREATE INDEX xm_subscription_log_user_idx ON xm_subscription_log (user_id, id DESC);
	-- それより前の解除は残っていないので、今の購読だけを、始めた日時の「購読した」として入れる。
	INSERT INTO xm_subscription_log (user_id, x_user_id, handle, action, status, actor, at)
	SELECT s.user_id, s.x_user_id, a.handle, 'subscribe', NULL, s.user_id, s.created_at
	FROM xm_subscription s JOIN xm_account a ON a.x_user_id = s.x_user_id
	ORDER BY s.created_at, s.user_id;
`}, {Version: 12, SQL: `
	-- Xで鍵アカウントになった人のポストを、モデレーター以外に隠す (#158)。理由を
	-- protected にして、モデレーターの非表示 (moderator) と取得の停止 (block) と分ける。
	ALTER TABLE xm_post DROP CONSTRAINT xm_post_hidden_reason_check;
	ALTER TABLE xm_post ADD CONSTRAINT xm_post_hidden_reason_check CHECK (hidden_reason IN ('moderator', 'block', 'protected'));
	-- 最後に分かった鍵の状態。プロフィールの中身 (payload) は、アカウントが
	-- 見つからなくなったときに消えるので、鍵の状態は別に持ち、公開のプロフィールが
	-- 取れたときにだけ false に戻す。
	ALTER TABLE xm_profile ADD COLUMN protected boolean NOT NULL DEFAULT false;
	UPDATE xm_profile SET protected = true WHERE payload->'protected' = 'true'::jsonb;
	-- いま鍵アカウントだと分かっている人の、表示中のポストを隠す。
	UPDATE xm_post p SET state = 'hidden', hidden_at = now(), hidden_by = NULL, hidden_reason = 'protected'
	FROM xm_profile pr
	WHERE pr.x_user_id = p.owner_id AND pr.protected AND p.state = 'visible';
`}, {Version: 13, SQL: `
	-- 「すべて」のタイムラインに出すアカウントを、認証バッジの種類と、アカウントごとの
	-- 指定で絞れるようにする (#169)。既定は4つ全部と「条件どおり」で、今までと同じ。
	ALTER TABLE xm_settings ADD COLUMN all_timeline_badges jsonb NOT NULL DEFAULT '["government","organization","individual","none"]';
	ALTER TABLE xm_account ADD COLUMN all_timeline text NOT NULL DEFAULT 'default'
		CHECK (all_timeline IN ('default', 'always', 'never'));
`}, {Version: 14, SQL: `
	-- fxtwitter-preview に最後に知らせた鍵の状態 (#159)。まだ知らせていなければ NULL。
	-- 今までに鍵アカウントと分かっていた人も、上げた後の最初のジョブで知らせる。
	ALTER TABLE xm_profile ADD COLUMN protected_reported boolean;
	CREATE INDEX xm_profile_unreported_idx ON xm_profile (x_user_id) WHERE protected IS DISTINCT FROM protected_reported;
`}, {Version: 15, SQL: `
	-- 取得の記録 (#138)。取得先ごとの回数とエラーの数を5分ごとに、エラーは1件ずつ残す。
	-- 保存の期間は fetch_record.go。
	CREATE TABLE xm_fetch_count (
		bucket_start timestamptz NOT NULL,
		source text NOT NULL,
		requests integer NOT NULL,
		errors integer NOT NULL,
		PRIMARY KEY (bucket_start, source)
	);
	CREATE TABLE xm_fetch_error (
		id bigserial PRIMARY KEY,
		at timestamptz NOT NULL,
		source text NOT NULL,
		kind text NOT NULL,
		target text NOT NULL,
		class text NOT NULL,
		detail text NOT NULL
	);
	CREATE INDEX xm_fetch_error_at_idx ON xm_fetch_error (at);
`}, {Version: 16, SQL: `
	-- Xで消えたポストを見つけるための確認 (#74)。next_check_at に確かめ、続けて
	-- 見つからなかった回数を check_misses に数える。今までのポストは、一度に
	-- 確かめに行かないよう1週間に散らす。
	ALTER TABLE xm_post ADD COLUMN next_check_at timestamptz;
	ALTER TABLE xm_post ADD COLUMN check_misses integer NOT NULL DEFAULT 0;
	UPDATE xm_post SET next_check_at = now() + random() * interval '7 days';
	CREATE INDEX xm_post_check_idx ON xm_post (next_check_at)
		WHERE (state = 'visible' AND NOT content_purged) OR (state = 'deleted' AND check_misses = 0);
	CREATE INDEX xm_post_deleted_idx ON xm_post (deleted_at) WHERE state = 'deleted' AND NOT content_purged;
`}, {Version: 17, SQL: `
	-- 巡回のたびに、フィードのIDをリポスト自体のIDとしても引く (PostHeads と
	-- ShownEntries)。索引が無く、リポストの表を全部読んでいた。
	CREATE INDEX xm_repost_repost_id_idx ON xm_repost (repost_id) WHERE repost_id IS NOT NULL;
`}}
