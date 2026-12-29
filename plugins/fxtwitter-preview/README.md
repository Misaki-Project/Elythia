<!-- SPDX-FileCopyrightText: syuilo and misskey-project -->
<!-- SPDX-License-Identifier: AGPL-3.0-only -->

# FxTwitter preview plugin v0.4.0

画像proxyはプロセス全体で受付を33件、画像本体の読み込み・デコードを同時1件に制限します。ヘッダー取得は並行でき、処理枠を待つ間は画像本体を読み込みません。応答用の画像バッファには合計128MiBの予約枠を設け、各要求の設定上限の2倍＋1KiBを読み込み前に予約します。受付枠とバッファ予約は、短い取得用タイムアウトでは解放せず、ホストがHTTP応答を完了するかクライアントが切断するまで保持します。これはプロセス全体のRSS上限ではありません。受付飽和やタイムアウトは従来と同じ「media unavailable」となり、キャンセルしても実行中の同期デコーダーが戻るまでは処理枠を保持します。外部取得の既定OFFと、各リクエストのノート閲覧権限・URL・MIME・サイズ検査は維持します。

既存 FxTwitter plugin の現在 SDK 向け独立 Go module と、詳細画面専用の frontend です。Go 1.27.3 と、root の `github.com/elythia-network/elythia/plugin` を使います。固定版ビルド・外部取得 OFF での確認・復旧は[日本語導入手順](../../docs/plugins/fxtwitter-install-ja.md)を参照してください。

`elythia-plugin.yml` は `disabled: true`、runtime の `externalFetchEnabled` は既定で `false` です。ビルドへの明示的な選択と、運用者による別途承認された外部取得の有効化が必要です。この移植では公開 repository、タグ、リリース、本番移行を作成しません。

## 公開経路と認可

カードにするリンクは `https://x.com/<ユーザー名>/status/<ID>` と、X が写真・動画の1つへ張る `.../status/<ID>/photo/<1〜4>`・`.../status/<ID>/video/<1〜4>` です (どれも同じポストのカードにします)。

ログインした viewer ごとに `notes/show` を呼び、note の可視性と、その note に含まれる正確な X/Twitter post ID を検証してから、公開 cache の参照・lease・画像・embed・video を許可します。権限と利用者別取得上限はホストの `admin/roles` checked policy (`canUseFxTwitterPreview`, `fxTwitterColdFetchesPerHour`, `fxTwitterColdFetchesPerDay`) だけで解決し、照会不能時は拒否します。Fx 管理画面/APIからロール・利用者ごとの権限値は変更できません。cache hit と lease 敗者は cold-fetch quota を消費しません。

Fx への送信は固定 `https://api.fxtwitter.com/2/status/{numeric-id}` のみです。host の SSRF 対策済み HTTP client を使い、redirect を拒否し、response bytes、text、media 件数と画像 decode の上限を維持します。note 本文、viewer ID、cookie、認証情報を Fx に送りません。

`externalFetchEnabled: false` は preview の外部 job 起動、queued fetch job、既存 cache descriptor の画像 proxy、embed capability の利用を止めます。capabilities と権限のある管理 read は利用できます。

画像・avatar・poster は認証済み same-origin route で毎回 note ACL を検証します。外部画像は、設定ファイルの `mediaImageHost` に書いたホストの HTTPS のみを許可します (下の「Xのメディアのホスト」)。response は `Cache-Control: private, no-store` とし、viewer の権限変更後に browser/shared cache から認証を迂回して再利用できない契約です。frontend は認証付き Blob 取得と活動状態の gate、abort・URL 解放を行います。

## 本文

本文とリンクは `fxtext` (`plugins/fxtwitter-preview/fxtext`) で `raw_text` と facet から組み立て、x-mirror と共有します (#91)。facet にハッシュタグが無くても本文の `#タグ` を拾い、このサーバーのハッシュタグ (`/tags/<タグ>`) へつなぎます。引用先のある投稿では、本文の末尾の引用先のURLを消します。

## コミュニティノートと「…」のメニュー

FxTwitter の `community_note` を、本文と同じく `fxtext` でリンクを元のURLに戻して読み、カードの本文の下に本体の折りたたみで閉じて出します (#145)。カードの下の「…」は本体のメニューで、「翻訳」(表示の言語と違うポストだけ)・「コミュニティノートを翻訳」(ノートのあるポストだけ)・「リンクをコピー」・「Xで開く」を出します。翻訳は本体のノートの翻訳と同じ設定 (管理画面の DeepL) とロール (`canUseTranslator`) で使え、カードを出しているノートを見られて、そのノートにポストのリンクがあるときだけ、キャッシュ済みのカードの内容を訳します (`/translate`)。同じ本文と言語の訳は、サーバーで直近の2000件を持ち、送り直しません。

## x-mirror へのつなぎ

x-mirror が有効で、見ている人がロールのポリシーで X のポストやプロフィールを見られるときは、カードの日時と引用先を x-mirror のポストの詳細へ、作者とメンションを x-mirror のプロフィールへつなぎます (#96)。見られないときや x-mirror が無いときは、今までどおり X へのリンクです。見られるかどうかは `plugin/x-mirror/me` に聞きます。

ポストを x-mirror で見られるときは、カードの下に、x-mirror でそのポストに付いているこのサーバーのリアクションを本体のノートと同じ部品で出し、「+」のボタンや既存のリアクションからリアクションできます (x-mirror 側にも同じものが付きます。#145)。画面に並んだカードの分は、1回にまとめて `plugin/x-mirror/reactions/summary` に聞きます。x-mirror が無い・無効・ポストを見られない・聞けないときは、リアクションを聞かず、何も出さず、エラーも出しません (カードは単体で今までどおり動きます)。

## cache と理由 DTO

post ごとの再取得間隔は既定 60 分です。これは lease/refetch の間隔で、保存行が 60 分で消えるという意味ではありません。利用者別 hourly/daily 上限は `admin/roles` の checked policy、全利用者・プロセス共通の hourly abuse cap は Fx 管理画面の global 設定、lease は PostgreSQL で管理します。旧 `role_rate_limit` 行と per-user 設定列は互換性のため保持しますが、現行 route の権限や取得上限には使いません。旧role-limit fieldsを含む更新payloadは拒否します。

成功した公開 payload は、一時的な network/read/timeout/429/5xx 失敗後にだけ `state: stale` として再利用できます。非一時的な unavailable/schema/disabled 等の完了は `last_success_payload` と時刻を破棄し、その後の network 失敗でも復活させません。新しい authoritative success は公開 cache を再設定できます。media/embed capability も失敗時に無効化します。

`CacheEntry.unavailableReason` は `deleted`, `suspended`, `private`, `blocked`, `unavailable`, `unknown`, `fetch_failed`, `protected` (鍵アカウント。下の「鍵アカウント」) のいずれかです。既知の理由は、bounded JSON の documented `status.type: tombstone`, `provider: twitter`, `reason` からだけ保持します。HTTP 404/410 は deletion、401/403 は private/suspended の証拠にしません。欠落・未知理由・不正 schema は `unknown`、一時的取得失敗は `fetch_failed` です。terms-withheld detector はありません。内部 error text と upstream message は公開しません。

引用 tombstone は本文を公開せず `PublicPost.quoteUnavailableReason` に既知理由または `unknown` を保持します。定義の根拠は [FxEmbed の Get post API](https://docs.fxembed.com/api/twitter/operations/2statusid/) の tombstone schema です。

## 鍵アカウント

鍵アカウントになった人のポストは、カードでもモデレーター以外に出しません (#159)。ポストの作者が鍵アカウントなら、カードの代わりに「鍵アカウントのため表示していません」と出し (`unavailableReason: protected`)、引用先の作者だけなら引用先を隠します (`quoteUnavailableReason: protected`)。画像・動画・翻訳・公式の埋め込みの経路も同じ条件で断り、再生中の動画も次の部分から止まります。保存済みのカードは消さないので、公開に戻ると元に戻ります。

鍵アカウントかどうかは、`lendBorrowers` に書いたプラグイン (x-mirror) が `/internal/protected-accounts` で知らせてきたものだけを使います。知らせるプラグインが無ければ、何も隠しません (取り直したときに X が非公開と答えれば、これまでどおりカードは出なくなります)。`/media/prepare` で出した画像の URL は、隠した後も期限 (10分) までは開けます。

## 他のプラグインへの取得枠の貸し出し

x-mirror のように FxTwitter から取る別のプラグインへ、global の hourly 枠を貸し出せます (#73)。貸すのは YAML の `lendBorrowers` に名前を書いたプラグインにだけで、既定は空 (誰にも貸さない) です。呼び出し元は `plugin.InternalCaller` で確かめ、名前が分からないリクエストは断ります。

- `POST /internal/lend` は status の取得 1 件分の枠を返します。優先度は `interactive` (詳細画面など) / `poll` (定期の取得) / `recheck` (削除の確認) で、貸せるのは global 枠から `lendReservePerHour` (既定 100) を除いた分のそれぞれ 100% / 80% / 50% までです。予約分はこのプラグイン自身のプレビューにだけ使います。`externalFetchEnabled` が false なら `disabled` で断ります
- `POST /internal/pause` は全体の停止中かだけを返し、枠を消費しません
- `POST /internal/video-mode` は、動画の再生方式 (`videoPlaybackMode`) を返します。`externalFetchEnabled` が false なら `linkOnly` を返します。x-mirror が同じ方式で動画を出すためのものです (#95)
- `POST /internal/usage` は、今の1時間に呼び出し元へ貸した数と、停止中ならいつまでとどのプラグインの報告かを返します。枠を消費しません。借り手の管理画面に出すためのものです
- `POST /internal/report-429` は、借り手が FxTwitter から 429 を受けたことを知らせます。取りに行く先の制限はサーバーの IP 単位なので、どの経路の 429 でも、このプラグイン自身の取得を含めて全体を止めます。止める長さは `pauseAfter429Minutes` (既定 15 分、1〜1440) と借り手が受けた `Retry-After` の長い方で、既に長い停止が入っていれば縮めません。このプラグイン自身の取得が 429 を受けたときも同じく止めます

管理画面 (`/admin/plugin/fxtwitter-preview`) の「今の1時間の取得」に、サーバー全体の使用数と上限、借り手ごとに貸した数、停止中ならいつまでとどのプラグインの報告かを出します (`/admin/status` の `usage`)。

## Xのメディアのホスト

Xの画像と動画のホスト名は、ソースに持たず、設定ファイルの `mediaImageHost` と `mediaVideoHost` に書きます (ホスト名だけで、スキーム・ポート・パスは付けません)。`externalFetchEnabled` が true なのにどちらかが無いと、起動の時点で設定の誤りとして止まります。2026年12月時点のXでは、次のとおりです。

```yaml
plugins:
  fxtwitter-preview:
    mediaImageHost: pbs.twimg.com
    mediaVideoHost: video.twimg.com
```

画像・avatar・poster の取得と、動画の中継は、このホストの HTTPS だけを許可します。x-mirror にも同じ名前の設定があり、それぞれに書きます。

## Xのメディアの取得の経由先

設定ファイルの `mediaProxy` に proxy のアドレス (`http://` `https://` `socks5://` `socks5h://`) を書くと、画像と動画のホスト (`mediaImageHost` と `mediaVideoHost`) からの取得だけを、そのproxyを経由させます (例: `http://100.64.0.10:3128`)。Tailscaleのアドレスや MagicDNS の名前も使えます。空 (既定) なら直接取りに行きます。proxyにつながらないときは直接には取りに行かず、取得の失敗として扱います。YouTube のサムネイルなど X 以外の取得と、FxTwitter への取得は、これまでどおり本体の client で行います。x-mirror にも同じ名前の設定があり、それぞれに書きます。

## 監査と migration

管理者・moderator 用の `audit_body_snapshot` は公開 cache と別です。既存 `body` は URL 展開、HTML entity decode、media facet 除去後の **normalized text** であり、Fx JSON や exact raw_text ではありません。新旧の全 audit DTO に `bodyFormat: normalized_text_v1` を明示し、body の再書き込み・raw retention の追加はしません。公開 DTO はこのラベルと監査本文を含みません。

migration 1–5 は既存 schema/data を保持します。追加 migration 6 は **non-ready の公開 cache fallback metadata と embed capability だけ**を無効化します。旧版で永久失敗した後にも残っていた payload を安全に区別できないため、既存 non-ready の一時失敗 fallback も再取得が必要です。successful ready payload、監査本文、監査 author snapshot、`x_user` / `x_post`、user note/account を変更しません。通常の新規 lease transition でも legacy permanent state の fallback を引き継ぎません。

migration 7 は、429 を受けたときの全体の停止を覚える `fetch_pause` (1 行だけ) を足します。既存の行は変えません。

`auditRetentionDays: 0` は無期限保持であり即時削除ではありません。明示設定した正数だけ daily bounded pruning を有効にします。既存 moderator delete の対象、確認、理由、権限、冪等なログを維持します。

## クリック発行の完全投稿 embed

`nativeProxy` では main/quote の各 X video に poster と個別の再生操作を表示し、選んだ1件だけを、一括で読まずに Range で少しずつ流します (#154)。再生を押すと、認証済みの `POST /media/video-stream` が login、checked role policy、note ACL と正確な status link、cache token/expiry を確かめ、取得元へ先頭の 1 KiB だけを取りに行って答えるかを確かめてから、本体の再生用の URL (`plugin.MediaURL`、最大6時間) を返します。メディアビューアの `<video>` はその URL の `GET /media/video-range` へ、再生とシークに合わせて Range で取りに来ます。どこまで先読みするかはブラウザに任せ、1回の応答は 4 MiB までです。各 Range でも checked role policy と note ACL を確かめ、URL を出したときの動画 (取得元の URL の要約) と今の cache の動画が違えば返しません。cache の取り直しの最中は最後に取れた中身で続け、投稿が取れなくなったら止めます。動画は長さでは画質を絞らず、ビットレートの上限 (2.5 Mbps) の中で一番高いものを選びます。upstream は `mediaVideoHost` に書いた HTTPS host、redirectなし、MP4 MIME/FTYP検証です。応答は `private, no-store` で、write deadline は2分です。raw video CDN URL は public DTO に含めません。

`officialEmbed` はクリック後の認証済み `POST /embed/shell` で完全投稿の `https://platform.twitter.com/embed/index.html` URL を発行します。post ID、cache-bound token、有効期限、引用 target、theme/lang、per-click nonce を検証し、note ACL を再確認します。`linkOnly` は embed と native playback capability を公開しません。元の `Tweet.html` 動画専用 presentation は使いません。

投稿に YouTube の動画が付いているとき、`officialEmbed` ではサムネイルを出しておき、押したときだけ本体の前面の再生画面 (`openYouTubePlayer`) で `youtube-nocookie.com` のプレイヤーを開きます (#89)。外を押すか Esc で閉じ、プレイヤーごと外すので再生も止まります。押すまでは YouTube へ通信しません。サーバーが公開するのは URL から取り出した11文字の動画の ID だけで、再生リストや時刻などは持ちません。FxTwitter の応答に再生時間が無いので、時間は出しません。`nativeProxy` と `linkOnly` では、ほかの外部の動画と同じくサムネイルだけを出します。古い cache にある embed token 付きの YouTube descriptor は、今までどおり capability として拒否します。

YouTube 以外の外部 video provider は poster と元の X 投稿リンクへの fallback に留めます。`linkOnly` は embed 発行を止めます。frontend は detail/CW reveal/active/viewport gate、mount/abort の cleanup、source-link UI を持ちます。動画モード省略時は `officialEmbed` ですが、外部取得の既定は OFF です。初回手順では `linkOnly` を明示し、公式 iframe は運営者が後で許可してもクリック後だけ読み込みます。

## 検証

独立 module 内で `GOWORK=off go test ./... -count=1`、`go vet ./...`、`go build ./...` を実行します。DB test は real PostgreSQL と一意の専用 schema を使用し、`MK_PLUGIN_TESTS_REQUIRE_DB=1` で DB 不在を失敗にします。外部 HTTP は手書き fixture のみです。`go mod tidy` は使いません。DB/race を含む最終検証結果は task report と CI を確認してください。
