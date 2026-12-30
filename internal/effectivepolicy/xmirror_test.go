package effectivepolicy

import (
	"math"
	"testing"
)

func TestXMirrorPolicyBounds(t *testing.T) {
	booleans := []any{true, false}
	notBoolean := []any{1, "true", nil}
	for _, tc := range []struct {
		key            string
		defaultValue   any
		valid, invalid []any
	}{
		{"canUseXMirrorTimeline", true, booleans, notBoolean},
		{"canViewXMirrorPost", true, booleans, notBoolean},
		{"canViewXMirrorProfile", true, booleans, notBoolean},
		{"canSubscribeXMirror", true, booleans, notBoolean},
		{"xMirrorSubscriptionLimit", 20, []any{0, 20, 1000, int64(5), float64(3)}, []any{-1, 1001, int64(-1), int64(1001), float64(1001), 1.5, "1", true, nil, math.NaN(), math.Inf(1)}},
		{"remoteNoteRetentionDays", 0, []any{0, 30, 3650, int64(5), float64(3)}, []any{-1, 3651, int64(-1), int64(3651), float64(3651), 1.5, "1", true, nil, math.NaN(), math.Inf(1)}},
	} {
		if Defaults()[tc.key] != tc.defaultValue {
			t.Fatalf("%sの既定値が不正: %v", tc.key, Defaults()[tc.key])
		}
		for _, v := range tc.valid {
			if !ValidatePolicyValue(tc.key, v) {
				t.Errorf("%s: 有効値を拒否: %v", tc.key, v)
			}
		}
		for _, v := range tc.invalid {
			if ValidatePolicyValue(tc.key, v) {
				t.Errorf("%s: 不正値を許可: %v", tc.key, v)
			}
		}
	}
}
