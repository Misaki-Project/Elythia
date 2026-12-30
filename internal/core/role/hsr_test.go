package role

import "testing"

func TestHSRPolicyAggregation(t *testing.T) {
	if got := aggregatePolicyValues("hsrRefreshIntervalMinutes", 10, []any{60, 5, int64(30)}); got != 5 {
		t.Fatalf("取得間隔は同優先度min: %v", got)
	}
	if got := aggregatePolicyValues("hsrRefreshIntervalMinutes", 10, []any{0, 1441, 1.5}); got != 10 {
		t.Fatalf("不正値を集約: %v", got)
	}
	if got := aggregatePolicyValues("hsrUidLimit", 1, []any{0, 2, 5}); got != 5 {
		t.Fatalf("UID上限は同優先度max: %v", got)
	}
	if got := aggregatePolicyValues("genshinUidLimit", 1, []any{0, 2, 5}); got != 5 {
		t.Fatalf("原神UID上限は同優先度max: %v", got)
	}
	if got := aggregatePolicyValues("deliveryTargetsPresetLimit", 5, []any{0, 3, 20}); got != 20 {
		t.Fatalf("配送先プリセット上限は同優先度max: %v", got)
	}
	// 0 は「消さない」なので、1つでもあれば 0。ほかは長いほう。
	for _, tc := range []struct {
		values []any
		want   int
	}{{[]any{30, 90, int64(7)}, 90}, {[]any{30, 0, 90}, 0}, {[]any{30, int64(0)}, 0}, {[]any{float64(0), 30}, 0}} {
		if got := aggregatePolicyValues("remoteNoteRetentionDays", 0, tc.values); got != tc.want {
			t.Fatalf("リモートのノートの保存日数 %v: %v", tc.values, got)
		}
	}
	if got := aggregatePolicyValues("genshinUidLimit", 1, []any{0}); got != 0 {
		t.Fatalf("原神UID上限0を維持: %v", got)
	}
}
