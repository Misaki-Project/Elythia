package fxtwitterpreview

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// **モデレーションログに書く操作には、frontend の表示名を付ける。** 無いと
// 管理画面のモデレーションログの見出しに、操作の英語の名前がそのまま出る。
func TestModerationLogActionsHaveFrontendLabels(t *testing.T) {
	// 操作の名前を書く形: modlog(req, "x" / action := "x" / action = "x" / Action: "x"。
	pattern := regexp.MustCompile(`(?:modlog\(req, |action(?:, info)? :?= |Action: +)"([A-Za-z][A-Za-z0-9]*)"`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	actions := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range pattern.FindAllStringSubmatch(string(src), -1) {
			actions[m[1]] = true
		}
	}
	// 抽出が空振りしたら緑にしない。
	if len(actions) < 1 {
		t.Fatalf("only %d actions were found: %v", len(actions), actions)
	}
	index, err := os.ReadFile(filepath.Join("frontend", "index.ts"))
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(index), "moderationLogActions: {")
	if start < 0 {
		t.Fatal("frontend/index.ts declares no moderationLogActions")
	}
	block := string(index)[start:]
	block = block[:strings.Index(block, "}")]
	for action := range actions {
		if !regexp.MustCompile(`(?m)^\s*` + action + `: '`).MatchString(block) {
			t.Errorf("moderation log action %q has no label in frontend/index.ts", action)
		}
	}
}
