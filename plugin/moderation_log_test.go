package plugin

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestModerationLogEntryValidate(t *testing.T) {
	ok := ModerationLogEntry{ModeratorID: "m", Action: "blockAccount", Target: "@a", Reason: "r", Info: map[string]any{"n": 1}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	edge := ok
	edge.Action = "a" + strings.Repeat("B", 63)
	edge.Target = strings.Repeat("t", MaxModerationLogTarget)
	edge.Reason = strings.Repeat("r", MaxModerationLogReason)
	edge.Preview = &ModerationLogPreview{Text: strings.Repeat("長", 5000), MediaCount: maxModerationLogMediaCount}
	if err := edge.Validate(); err != nil {
		t.Fatalf("limits rejected: %v", err)
	}
	edge.Preview.MediaCount = ModerationLogMediaUnknown
	if err := edge.Validate(); err != nil {
		t.Fatalf("unknown media rejected: %v", err)
	}
	bad := map[string]func(*ModerationLogEntry){
		"no moderator":     func(e *ModerationLogEntry) { e.ModeratorID = "" },
		"empty action":     func(e *ModerationLogEntry) { e.Action = "" },
		"action with dot":  func(e *ModerationLogEntry) { e.Action = "block.account" },
		"digit first":      func(e *ModerationLogEntry) { e.Action = "1block" },
		"long action":      func(e *ModerationLogEntry) { e.Action = "a" + strings.Repeat("B", 64) },
		"long target":      func(e *ModerationLogEntry) { e.Target = strings.Repeat("t", MaxModerationLogTarget+1) },
		"long reason":      func(e *ModerationLogEntry) { e.Reason = strings.Repeat("r", MaxModerationLogReason+1) },
		"invalid utf-8":    func(e *ModerationLogEntry) { e.Reason = "\xff" },
		"bad target utf-8": func(e *ModerationLogEntry) { e.Target = "\xff" },
		"not json":         func(e *ModerationLogEntry) { e.Info = map[string]any{"f": func() {}} },
		"preview utf-8":    func(e *ModerationLogEntry) { e.Preview = &ModerationLogPreview{Text: "\xff"} },
		"negative media": func(e *ModerationLogEntry) {
			e.Preview = &ModerationLogPreview{MediaCount: ModerationLogMediaUnknown - 1}
		},
		"too much media": func(e *ModerationLogEntry) {
			e.Preview = &ModerationLogPreview{MediaCount: maxModerationLogMediaCount + 1}
		},
		"too large": func(e *ModerationLogEntry) {
			e.Info = map[string]any{"s": strings.Repeat("x", MaxModerationLogInfoBytes)}
		},
	}
	for name, edit := range bad {
		e := ok
		edit(&e)
		if err := e.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestModerationLogPreviewShortened(t *testing.T) {
	cases := []struct {
		name, in, want string
		truncated      bool
	}{
		{"empty", "", "", false},
		{"short", "こんにちは", "こんにちは", false},
		{"exactly the limit", strings.Repeat("あ", ModerationLogPreviewRunes), strings.Repeat("あ", ModerationLogPreviewRunes), false},
		{"one over the limit counts characters not bytes", strings.Repeat("あ", ModerationLogPreviewRunes+1), strings.Repeat("あ", ModerationLogPreviewRunes), true},
		{"newlines and runs of spaces become one space", "  一行目\n\n二行目\t  三行目  ", "一行目 二行目 三行目", false},
		{"spaces are folded before counting", strings.Repeat("a\n\n", 20), strings.TrimSpace(strings.Repeat("a ", 16)), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, truncated := ModerationLogPreview{Text: c.in}.Shortened()
			if got != c.want || truncated != c.truncated {
				t.Errorf("Shortened(%q) = %q, %v; want %q, %v", c.in, got, truncated, c.want, c.truncated)
			}
		})
	}
}

type plainContext struct{ Context }

func TestLogModerationNeedsTheExtension(t *testing.T) {
	err := LogModeration(plainContext{}, context.Background(), ModerationLogEntry{ModeratorID: "m", Action: "x"})
	if !errors.Is(err, ErrModerationLogUnavailable) {
		t.Fatalf("err = %v", err)
	}
	// 不正なエントリは、拡張の有無より先に断る。
	if err := LogModeration(plainContext{}, context.Background(), ModerationLogEntry{Action: "x"}); err == nil || errors.Is(err, ErrModerationLogUnavailable) {
		t.Fatalf("invalid entry = %v", err)
	}
}
