package xmirror

import (
	"context"
	"strconv"
	"time"
)

// リポストは、誰が (reposter)・どのポストを・いつリポストしたかで xm_repost に持つ。
// FxTwitter の返す一覧では、リポストは元のポストそのもの (ID も時刻も元のもの) で、
// リポスト自体のIDと時刻は、フィードの「RT @…」の形の項目でしか分からない。
// 一覧はリポストした時刻の順に並ぶので、それ以外はその並びから時刻を見積もる。

// twitterEpochMillis is the start of X's IDs (Snowflake).
const twitterEpochMillis = 1288834974657

// snowflakeTime is when an X ID was made. IDの上位の桁がミリ秒の時刻になっている。
func snowflakeTime(id string) (time.Time, bool) {
	if !statusIDPattern.MatchString(id) {
		return time.Time{}, false
	}
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.UnixMilli(int64(n>>22) + twitterEpochMillis).UTC(), true
}

// listItem is one entry of an account's timeline as listed, newest first.
type listItem struct {
	postID  string
	created time.Time // ポストの時刻 (リポストなら元のポストの時刻)
	repost  bool
	// repostID and exact are set when the repost's own ID is known.
	repostID string
	exact    *time.Time
	// known is false for entries that were not read this time (取りに行けなかった)。
	known bool
}

// repostTimes estimates when each entry got its place in the list.
//
// ポストはポストの時刻、IDの分かるリポストはその時刻。分からないリポストは、
// すぐ下 (古い側) の項目より後 (1ミリ秒後) とし、元のポストの時刻より前にはしない。
// 一覧はこの時刻の順に並んでいるので、下の項目より古くはなく、どの項目にも当たる
// 下限から見積もると、最初にまとめて取り込んだときも並びが崩れない。下の項目と
// 同じ時刻にすると、同じ時刻の並びが一覧のキーの順になり、一覧と逆になりうる。
func repostTimes(items []listItem) []time.Time {
	out := make([]time.Time, len(items))
	var below time.Time
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if !it.known {
			continue
		}
		at := it.created
		switch {
		case it.exact != nil:
			at = *it.exact
		case it.repost && !at.After(below):
			at = below.Add(time.Millisecond)
		}
		out[i] = at
		below = at
	}
	return out
}

// recordReposts records the reposts among items as reposts by reposterID.
func (p *poller) recordReposts(ctx context.Context, reposterID string, items []listItem, now time.Time) error {
	times := repostTimes(items)
	for i, it := range items {
		if !it.known || !it.repost {
			continue
		}
		if err := p.store.RecordRepost(ctx, reposterID, it.postID, it.repostID, times[i], now); err != nil {
			return err
		}
	}
	return nil
}
