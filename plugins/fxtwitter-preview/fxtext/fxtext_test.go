// SPDX-FileCopyrightText: syuilo and misskey-project
// SPDX-License-Identifier: AGPL-3.0-only

package fxtext

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

// sliceUTF16 is how the browser reads an entity range (JS string indices).
func sliceUTF16(s string, start, end int) string {
	u := utf16.Encode([]rune(s))
	return string(utf16.Decode(u[start:end]))
}

func TestTextStripsTrailingQuoteURLFromFacet(t *testing.T) {
	raw := RawText{
		Text: "これ見て https://t.co/abc",
		Facets: []Facet{{
			Type: "url", Indices: []int{5, 21}, Original: "https://t.co/abc",
			Replacement: "https://x.com/alice/status/1001", Display: "x.com/alice/status/1001",
		}},
	}
	text, entities := Text("", raw, "1001")
	if text != "これ見て" || len(entities) != 0 {
		t.Fatalf("text=%q entities=%v", text, entities)
	}
}

func TestTextStripsTrailingQuoteURLWithoutRawText(t *testing.T) {
	text, _ := Text("これ見て\nhttps://twitter.com/alice/status/1001?s=20 ", RawText{}, "1001")
	if text != "これ見て" {
		t.Fatalf("text=%q", text)
	}
}

func TestTextKeepsURLsThatAreNotTheTrailingQuote(t *testing.T) {
	cases := []struct {
		name, plain, quoteID string
	}{
		{"no quote", "見て https://x.com/alice/status/1001", ""},
		{"other post", "見て https://x.com/alice/status/1002", "1001"},
		{"not at the end", "https://x.com/alice/status/1001 を見て", "1001"},
		{"other site", "見て https://example.com/alice/status/1001", "1001"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if text, _ := Text(tc.plain, RawText{}, tc.quoteID); text != tc.plain {
				t.Fatalf("text=%q", text)
			}
		})
	}
}

func TestTextKeepsQuoteURLWhenAFacetEndsAfterIt(t *testing.T) {
	// 末尾のURLが facet の範囲に含まれるなら、facet の方で判断する(ここでは別のURL)。
	raw := RawText{
		Text:   "見て https://t.co/zzz",
		Facets: []Facet{{Type: "url", Indices: []int{3, 19}, Original: "https://t.co/zzz", Replacement: "https://example.com/a"}},
	}
	text, entities := Text("", raw, "1001")
	if text != "見て https://example.com/a" || len(entities) != 1 {
		t.Fatalf("text=%q entities=%v", text, entities)
	}
}

func TestTextFindsHashtagsWithoutFacets(t *testing.T) {
	text, entities := Text("基本情報\n\n#無限大ANANTA と ＃テスト #123 a#b https://e.example/#frag #tag_2", RawText{}, "")
	var got []string
	for _, e := range entities {
		if e.Kind == "url" && e.Href == "https://e.example/#frag" {
			continue // facet の無いURLはリンクにする (TestTextLinksURLsWithoutFacets)
		}
		if e.Kind != "hashtag" {
			t.Fatalf("unexpected entity %+v", e)
		}
		if sliceUTF16(text, e.Start, e.End) != e.Display {
			t.Fatalf("range %d..%d reads %q, want %q", e.Start, e.End, sliceUTF16(text, e.Start, e.End), e.Display)
		}
		got = append(got, e.Tag)
	}
	if want := []string{"無限大ANANTA", "テスト", "tag_2"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tags=%v want %v", got, want)
	}
}

// facet の無いURLの中の # は、URLの一部としてハッシュタグにしない。
func TestTextDoesNotFindHashtagsInsideURLs(t *testing.T) {
	for _, text := range []string{
		"見て https://example.com/path#section",
		"見て https://example.com/a?b=1&c=#x",
		"https://example.com/#top と",
		"見て https://example.com/a.#b",
	} {
		_, entities := Text(text, RawText{}, "")
		for _, e := range entities {
			if e.Kind == "hashtag" {
				t.Errorf("%q: entities=%+v", text, entities)
			}
		}
	}
	if _, entities := Text("https://example.com/a #タグ", RawText{}, ""); len(entities) != 2 || entities[1].Tag != "タグ" {
		t.Fatalf("a hashtag after a URL was lost: %+v", entities)
	}
}

// raw_text の無い応答や古い本文では、本文に書かれた http(s) のURLをリンクにする。
// http(s) でないものや読めないものはリンクにしない。
func TestTextLinksURLsWithoutFacets(t *testing.T) {
	text, entities := Text("見て 🎉 https://example.com/a?b=1 と http://example.org/ だけ。ftp://example.net/x https://user@example.com/", RawText{}, "")
	var hrefs []string
	for _, e := range entities {
		if e.Kind != "url" {
			t.Fatalf("unexpected entity %+v", e)
		}
		if sliceUTF16(text, e.Start, e.End) != e.Display {
			t.Fatalf("range %d..%d reads %q, want %q", e.Start, e.End, sliceUTF16(text, e.Start, e.End), e.Display)
		}
		hrefs = append(hrefs, e.Href)
	}
	if want := []string{"https://example.com/a?b=1", "http://example.org/"}; !reflect.DeepEqual(hrefs, want) {
		t.Fatalf("hrefs=%v want %v", hrefs, want)
	}

	raw := RawText{
		Text:   "見て https://t.co/abc",
		Facets: []Facet{{Type: "url", Indices: []int{3, 19}, Original: "https://t.co/abc", Replacement: "https://example.com/long"}},
	}
	_, entities = Text("見て https://example.com/long", raw, "")
	if len(entities) != 1 || entities[0].Href != "https://example.com/long" {
		t.Fatalf("facet URL was linked twice: %+v", entities)
	}
	// 文末の句読点や、対の無い閉じ括弧はリンクの先に含めず、本文の文字として残す。
	text, entities = Text("見て https://example.com/a。(https://example.com/b) https://en.example/wiki/A_(B). 終わり", RawText{}, "")
	hrefs = nil
	for _, e := range entities {
		if sliceUTF16(text, e.Start, e.End) != e.Display {
			t.Fatalf("range %d..%d reads %q, want %q", e.Start, e.End, sliceUTF16(text, e.Start, e.End), e.Display)
		}
		hrefs = append(hrefs, e.Href)
	}
	if want := []string{"https://example.com/a", "https://example.com/b", "https://en.example/wiki/A_(B)"}; !reflect.DeepEqual(hrefs, want) {
		t.Fatalf("hrefs=%v want %v", hrefs, want)
	}
	if text != "見て https://example.com/a。(https://example.com/b) https://en.example/wiki/A_(B). 終わり" {
		t.Fatalf("text changed: %q", text)
	}

	// raw_text があれば facet だけを使う。置き換え先の無い短縮URLは文字のまま。
	if _, entities = Text("見て https://t.co/abc", RawText{Text: "見て https://t.co/abc"}, ""); len(entities) != 0 {
		t.Fatalf("URL without a facet was linked although raw_text exists: %+v", entities)
	}
}

func TestTextHashtagOffsetsCountSurrogatePairs(t *testing.T) {
	text, entities := Text("😀 #タグ", RawText{}, "")
	if len(entities) != 1 || entities[0].Start != 3 || entities[0].End != 6 || sliceUTF16(text, 3, 6) != "#タグ" {
		t.Fatalf("entities=%+v", entities)
	}
}

func TestTextDoesNotDuplicateFacetHashtags(t *testing.T) {
	raw := RawText{Text: "#tag と #other", Facets: []Facet{{Type: "hashtag", Indices: []int{0, 4}, Original: "#tag"}}}
	_, entities := Text("", raw, "")
	if len(entities) != 2 || entities[0].Tag != "tag" || entities[1].Tag != "other" || entities[0].Start > entities[1].Start {
		t.Fatalf("entities=%+v", entities)
	}
}

func TestStatusIDOfURL(t *testing.T) {
	cases := map[string]string{
		"https://x.com/alice/status/1001":           "1001",
		"https://twitter.com/alice/status/1001?s=1": "1001",
		"https://mobile.twitter.com/i/status/1001":  "1001",
		"https://x.com/i/web/status/1001":           "1001",
		"http://www.x.com/alice/statuses/1001/":     "1001",
		"https://x.com/alice":                       "",
		"https://x.com.evil.example/a/status/1001":  "",
		"https://example.com/alice/status/1001":     "",
	}
	for in, want := range cases {
		if got := StatusIDOfURL(in); got != want {
			t.Errorf("%s: got %q want %q", in, got, want)
		}
	}
}

func TestURLHelpers(t *testing.T) {
	if SafeHTTPURL("javascript:alert(1)") != "" || SafeHTTPURL("https://u:p@e.example/") != "" || SafeHTTPURL("https://e.example/a") != "https://e.example/a" {
		t.Fatal("SafeHTTPURL")
	}
	if XProfileURL("alice") != "https://x.com/alice" || XProfileURL("bad name") != "" {
		t.Fatal("XProfileURL")
	}
}

func TestTextKeepsTrailingFacetURLOfAnotherPost(t *testing.T) {
	raw := RawText{
		Text:   "見て https://t.co/zzz",
		Facets: []Facet{{Type: "url", Indices: []int{3, 19}, Original: "https://t.co/zzz", Replacement: "https://x.com/alice/status/1002"}},
	}
	text, entities := Text("", raw, "1001")
	if text != "見て https://x.com/alice/status/1002" || len(entities) != 1 {
		t.Fatalf("text=%q entities=%v", text, entities)
	}
}

// 本文から拾ったハッシュタグも、facet のものと位置の順に並ぶ(描画は前から順に読む)。
func TestTextOrdersFoundHashtagsWithFacets(t *testing.T) {
	raw := RawText{Text: "#first と #second", Facets: []Facet{{Type: "hashtag", Indices: []int{9, 16}, Original: "#second"}}}
	_, entities := Text("", raw, "")
	if len(entities) != 2 || entities[0].Tag != "first" || entities[1].Tag != "second" {
		t.Fatalf("entities=%+v", entities)
	}
}

// 長い本文でハッシュタグとURLが交互に並んでも、位置を前に進めながら数える。
// 絵文字 (UTF-16 で2単位) を挟んでも位置がずれず、URLの中の # は拾わない。
func TestHashtagsAmongManyURLs(t *testing.T) {
	var b strings.Builder
	for i := range 500 {
		fmt.Fprintf(&b, "🎉#tag%d https://e.example/a?b=#x%d ", i, i)
	}
	text, entities := Text(b.String(), RawText{}, "")
	tags := 0
	for _, e := range entities {
		if sliceUTF16(text, e.Start, e.End) != e.Display {
			t.Fatalf("range %d..%d reads %q, want %q", e.Start, e.End, sliceUTF16(text, e.Start, e.End), e.Display)
		}
		if e.Kind == "hashtag" {
			if !strings.HasPrefix(e.Tag, "tag") {
				t.Fatalf("a # inside a URL became a hashtag: %+v", e)
			}
			tags++
		}
	}
	if tags != 500 {
		t.Fatalf("hashtags = %d", tags)
	}
	// raw_text があれば本文のURLはリンクにしないが、その中の # はやはり拾わない。
	_, entities = Text(b.String(), RawText{Text: b.String()}, "")
	if len(entities) != 500 {
		t.Fatalf("entities with raw_text = %d", len(entities))
	}
	for _, e := range entities {
		if e.Kind != "hashtag" || !strings.HasPrefix(e.Tag, "tag") {
			t.Fatalf("unexpected entity %+v", e)
		}
	}
}
