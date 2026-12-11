# x-mirror

Xのアカウントを読み取り専用で購読し、そのポストをElythiaの中のタイムラインで読めるようにするプラグインです (#74)。Xへの操作はせず、連合にも出しません。取得はFxTwitterを通し、status の取得枠は fxtwitter-preview から借ります (#73)。

## 有効にする

既定では無効です (`elythia-plugin.yml` の `disabled: true`)。fxtwitter-preview と一緒にビルドに含め、両方の設定を足してから有効にします。

```yaml
plugins:
  fxtwitter-preview:
    lendBorrowers: [x-mirror]   # x-mirrorに取得枠を貸す
  x-mirror:
    enabled: true
    externalFetchEnabled: false # 外への取得。確かめてから true にする
```

`externalFetchEnabled` が false の間は、保存済みのものだけを見せ、FxTwitterへは取りに行きません。

| キー | 既定 | 範囲 | 意味 |
|---|---|---|---|
| `externalFetchEnabled` | false | | 外への取得をするか |
| `feedURLTemplate` | `https://fxtwitter.com/{handle}/feed.xml` | `https://` で始まり `{handle}` を1つ含む | 新しいポストを見つけるフィードのURL |
| `feedPerHour` | 120 | 1〜10000 | 新しいポストを見つけるフィードの取得の、1時間あたりの上限(このプラグインの枠) |
| `treePerHour` | 30 | 0〜10000 | 返信の一覧(会話)・プロフィール・プロフィールのポストの一覧の取得の、1時間あたりの上限(このプラグインの枠) |
| `requestTimeoutSeconds` | 10 | 1〜30 | 1回の取得の時間切れ |
| `maxResponseBytes` | 1 MiB | 1 KiB〜4 MiB | 応答の大きさの上限 |
| `mediaMaxBytes` | 10 MiB | 1 KiB〜50 MiB | 画像を中継するときの、1つの画像の大きさの上限 |
| `pollAccountsPerRun` | 5 | 1〜100 | 1回の巡回で見るアカウントの数 |
| `newPostsPerPoll` | 10 | 1〜50 | 1回の巡回で1アカウントから新しく取り込むポストの数の上限 |

status (ポスト1件) の取得は fxtwitter-preview の枠を借ります。FxTwitterから429を受けたら、どちらのプラグインの取得も止まります。

FxTwitterの既定のタイムライン (`feed.xml` と `/2/profile/<ユーザー名>/statuses`) は、返信を含むもの (`with_replies=1`) が動いている間も落ちることがあります。既定が5xxや想定外の応答を返したら、返信を含むタイムラインをJSONで取り、他人への返信を除いて使います (誰宛てか分からない返信も除きます)。こちらはポストの中身まで返すので、statusを取りに行かず、fxtwitter-previewの枠も借りません。一度切り替えたら1時間は既定を試さず、過ぎたら既定に戻してみます。プロフィールの「ポスト」のタブも同じです。両方とも取れないときは、既定の方の失敗を記録してログに出し、購読の画面とプロフィールに「いまは取得できていません」と出します。

## 管理画面

`/admin/plugin/x-mirror` で、次を決めます。

- 購読の受け付け方: 承認制 (`approval`、既定) か自由 (`open`)
- サーバー全体で購読するアカウントの上限 (既定200)
- 更新の段階: 購読者のうち最近開いた人と最近使った人の数で、巡回の間隔を決める (既定は、10分以内に開いた人が3人以上なら30分ごと、1人以上なら60分ごと、24時間以内に使った人がいれば12時間ごと)
- 取得を止めたXのアカウントの一覧
- 今の1時間の取得: このプラグインの枠(フィード、返信とプロフィール)の使用数、fxtwitter-previewから借りた数、429で止まっているか、既定のタイムラインから切り替えているか

利用者ごとの可否と購読数の上限は、ロールのポリシー (`canUseXMirrorTimeline` / `canViewXMirrorPost` / `canViewXMirrorProfile` / `canSubscribeXMirror` / `xMirrorSubscriptionLimit`) で決めます (#77)。

## 画面

ログインしている利用者だけが使えます (#79)。

- タイムラインの「X」のタブと、デッキの「X」のカラム (#75)。「購読中」と「すべて」を切り替えられる
- ポストの詳細 (`/plugin/x-mirror/post/<ID>`): 「Elythiaでの反応」(ポストへの反応・リノート・リアクション) と「Xでの反応」(リプライ・引用) の2段のタブ。Xの引用は一覧を取れないので、保存済みのものだけを出す
- Xのプロフィール (`/plugin/x-mirror/user/<ユーザー名>`): 「ポスト」「返信を含むポスト」「メディア」のタブ。固定ポストと関連アカウントは、FxTwitterが返さないので出さない
- 購読の管理 (`/plugin/x-mirror/subscriptions`)

ポストの下のボタンは、本体のノートと同じくリノート・リアクション・その他の3つです。リノートのボタンから、XのURLだけのノート (リノート) と、ひとこと添えたノート (引用) を選べます。リアクションはElythiaの中だけで、連合には出ません。Xへの返信はできません。

## モデレーション

モデレーターは、ポストの「…」から非表示と再表示を、プロフィールのバナー右上の「…」からアカウントの取得の停止と再開を行えます。停止するときは、保存済みのポストとプロフィールを消すか、隠すだけにするかを選べます。これらの操作と、購読の承認・却下、設定の変更は、本体のモデレーションログに残ります (#78)。
