// SPDX-FileCopyrightText: syuilo and misskey-project
// SPDX-License-Identifier: AGPL-3.0-only

// Package fxtext builds the visible text and its links of a FxTwitter status.
//
// fxtwitter-preview のカードと x-mirror のポストで、本文の組み立てを揃えるために
// 切り出してある (#91)。外部への依存を持たないので、x-mirror からも読める。
package fxtext

import (
	"html"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Entity is one link inside the visible text. Start と End は、見える本文の
// UTF-16 の位置 (ブラウザの文字列の添字と同じ単位)。
type Entity struct {
	Kind    string `json:"kind"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
	Href    string `json:"href,omitempty"`
	Display string `json:"display"`
	Tag     string `json:"tag,omitempty"`
}

// Facet is one range of FxTwitter's raw_text.
type Facet struct {
	Type        string `json:"type"`
	Indices     []int  `json:"indices"`
	Original    string `json:"original"`
	Replacement string `json:"replacement"`
	Display     string `json:"display"`
}

// RawText is FxTwitter's raw_text.
type RawText struct {
	Text   string  `json:"text"`
	Facets []Facet `json:"facets"`
}

var userPattern = regexp.MustCompile(`^[A-Za-z0-9_]{1,15}$`)

// SafeHTTPURL returns raw when it is an absolute http(s) URL without userinfo.
func SafeHTTPURL(raw string) string {
	if len(raw) > 4096 {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	return u.String()
}

// XProfileURL returns the X profile URL of a handle, or "" for an invalid one.
func XProfileURL(handle string) string {
	if !userPattern.MatchString(handle) {
		return ""
	}
	return "https://x.com/" + handle
}

func normalize(plain string, raw RawText) (string, []Entity) {
	if raw.Text == "" {
		return html.UnescapeString(plain), nil
	}
	text := raw.Text
	encoded := utf16.Encode([]rune(text))
	facets := append([]Facet(nil), raw.Facets...)
	sort.SliceStable(facets, func(i, j int) bool {
		if len(facets[i].Indices) != 2 || len(facets[j].Indices) != 2 {
			return len(facets[i].Indices) == 2
		}
		return facets[i].Indices[0] < facets[j].Indices[0]
	})
	output := make([]uint16, 0, len(encoded))
	entities := make([]Entity, 0, len(facets))
	// Facet offsets and originals belong to the raw UTF-16 text. Match them
	// before decoding, then decode each visible output fragment exactly once.
	appendVisible := func(value string) {
		output = append(output, utf16.Encode([]rune(html.UnescapeString(value)))...)
	}
	appendVisibleUnits := func(value []uint16) {
		appendVisible(string(utf16.Decode(value)))
	}
	// indices は文字 (コードポイント) 単位で来る。UTF-16 の単位として読むと、範囲の前に
	// 絵文字などのサロゲートペアがあるときに位置がずれ、original と一致せずに飛ばされる (#56)。
	// 文字単位で一致しないときだけ、UTF-16 の単位としても試す。
	runeOffsets := make([]int, 0, len(encoded)+1)
	offset := 0
	for _, r := range text {
		runeOffsets = append(runeOffsets, offset)
		offset += len(utf16.Encode([]rune{r}))
	}
	runeOffsets = append(runeOffsets, offset)
	cursor := 0
	resolve := func(start, end int, kind, want string) (int, int, string, bool) {
		candidates := make([][2]int, 0, 2)
		if start >= 0 && start <= end && end < len(runeOffsets) {
			candidates = append(candidates, [2]int{runeOffsets[start], runeOffsets[end]})
		}
		candidates = append(candidates, [2]int{start, end})
		valid := make([][2]int, 0, len(candidates))
		for _, c := range candidates {
			if c[0] < cursor || c[0] < 0 || c[1] <= c[0] || c[1] > len(encoded) {
				continue
			}
			valid = append(valid, c)
		}
		for _, c := range valid {
			original := string(utf16.Decode(encoded[c[0]:c[1]]))
			// original が無い応答では一致を確かめられないので、種類に合う形 (URL なら http で
			// 始まる、など) の候補を採る。どちらも合わなければ、これまでどおり UTF-16 の位置を使う。
			if want == original || (want == "" && facetLooksLike(kind, original)) {
				return c[0], c[1], original, true
			}
		}
		if want == "" && len(valid) > 0 {
			c := valid[len(valid)-1]
			return c[0], c[1], string(utf16.Decode(encoded[c[0]:c[1]])), true
		}
		return 0, 0, "", false
	}
	for _, facet := range facets {
		if len(facet.Indices) != 2 {
			continue
		}
		start, end, original, ok := resolve(facet.Indices[0], facet.Indices[1], facet.Type, facet.Original)
		if !ok {
			continue
		}
		appendVisibleUnits(encoded[cursor:start])
		visibleOriginal := html.UnescapeString(original)
		entity := Entity{Kind: facet.Type, Start: len(output), Display: visibleOriginal}
		switch facet.Type {
		case "url":
			entity.Href = SafeHTTPURL(html.UnescapeString(facet.Replacement))
			if entity.Href == "" {
				appendVisible(original)
				cursor = end
				continue
			}
			entity.Display = entity.Href
			output = append(output, utf16.Encode([]rune(entity.Href))...)
		case "media":
			cursor = end
			if cursor < len(encoded) && len(output) > 0 && output[len(output)-1] == ' ' && encoded[cursor] == ' ' {
				cursor++
			} else if cursor == len(encoded) && len(output) > 0 && output[len(output)-1] == ' ' {
				output = output[:len(output)-1]
			}
			continue
		case "hashtag":
			entity.Tag = strings.TrimPrefix(strings.TrimPrefix(visibleOriginal, "#"), "＃")
			if entity.Tag == "" || len(entity.Tag) > 256 || strings.IndexFunc(entity.Tag, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
				appendVisible(original)
				cursor = end
				continue
			}
			appendVisible(original)
		case "mention":
			handle := strings.TrimPrefix(strings.TrimPrefix(visibleOriginal, "@"), "＠")
			entity.Href = XProfileURL(handle)
			if entity.Href == "" {
				appendVisible(original)
				cursor = end
				continue
			}
			appendVisible(original)
		default:
			appendVisible(original)
			cursor = end
			continue
		}
		entity.End = len(output)
		entities = append(entities, entity)
		cursor = end
	}
	appendVisibleUnits(encoded[cursor:])
	return string(utf16.Decode(output)), entities
}

// facetLooksLike は、original の無い範囲が、その種類の範囲として自然な形かを見る。
func facetLooksLike(kind, value string) bool {
	switch kind {
	case "url", "media":
		return strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://")
	case "hashtag":
		return strings.HasPrefix(value, "#") || strings.HasPrefix(value, "＃")
	case "mention":
		return strings.HasPrefix(value, "@") || strings.HasPrefix(value, "＠")
	default:
		return false
	}
}

// Text builds the visible text of a status and its links.
//
// plain は FxTwitter の text、raw は raw_text。quoteID が空でなければ、本文の
// 末尾にある引用先のURLを消す (引用先はカードやポストの中に別に出すので、
// URL が残ると同じものを2度見せることになる)。facet にハッシュタグが無くても、
// 本文の #タグ はハッシュタグとして拾う。
func Text(plain string, raw RawText, quoteID string) (string, []Entity) {
	text, entities := normalize(plain, raw)
	text, entities = stripQuoteURL(text, entities, quoteID)
	if raw.Text == "" {
		// raw_text の無い応答 (#91 より前に保存した本文を含む) では、facet が無いので
		// 本文のURLをそのままリンクにする。raw_text があるときは facet だけを使い、
		// 置き換え先の読めない短縮URLは文字のまま残す (fxtwitter-preview の方針)。
		entities = addURLs(text, entities)
	}
	return text, addHashtags(text, entities)
}

var statusURLPattern = regexp.MustCompile(`^https?://(?:(?:www|mobile)\.)?(?:x|twitter)\.com/(?:[A-Za-z0-9_]{1,15}|i(?:/web)?)/status(?:es)?/([0-9]{1,20})(?:[/?#].*)?$`)

// StatusIDOfURL returns the post ID that an X status URL points at, or "".
func StatusIDOfURL(raw string) string {
	m := statusURLPattern.FindStringSubmatch(raw)
	if m == nil {
		return ""
	}
	return m[1]
}

func stripQuoteURL(text string, entities []Entity, quoteID string) (string, []Entity) {
	if quoteID == "" {
		return text, entities
	}
	units := utf16.Encode([]rune(text))
	end := len(units)
	for end > 0 && isSpaceUnit(units[end-1]) {
		end--
	}
	if n := len(entities); n > 0 {
		last := entities[n-1]
		if last.Kind == "url" && last.End == end && StatusIDOfURL(last.Href) == quoteID {
			return trimTrailingSpace(string(utf16.Decode(units[:last.Start]))), entities[:n-1]
		}
	}
	// raw_text の無い応答では、本文の末尾の URL そのものを見る。
	start := end
	for start > 0 && !isSpaceUnit(units[start-1]) {
		start--
	}
	if start == end || StatusIDOfURL(string(utf16.Decode(units[start:end]))) != quoteID {
		return text, entities
	}
	for _, e := range entities {
		if e.End > start {
			return text, entities
		}
	}
	return trimTrailingSpace(string(utf16.Decode(units[:start]))), entities
}

func isSpaceUnit(u uint16) bool {
	return u < 0xD800 && unicode.IsSpace(rune(u))
}

func trimTrailingSpace(s string) string {
	return strings.TrimRightFunc(s, unicode.IsSpace)
}

// hashtagPattern は X のハッシュタグの近似。前が文字・数字・_・&・/ でない位置の
// #(全角の＃も)から、文字・結合文字・数字・_ が続く範囲。
var hashtagPattern = regexp.MustCompile(`(?:^|[^\p{L}\p{M}\p{N}_&/#＃])([#＃])([\p{L}\p{M}\p{N}_]+)`)

// urlSpan is a URL written in the text without a facet. その中の # はURLの一部
// (https://example.com/a#b の #b) なので、ハッシュタグとして拾わない。
// 日本語の文では、URLの直後に空白を置かずに句読点や括弧が続くので、そこで止める
// (URLの中のそれらの文字は、ふつうはエンコードされている)。
var urlSpan = regexp.MustCompile(`https?://[^\s<>"'「」『』（）【】。、！？]+`)

// addURLs links the http(s) URLs written in a text that came without facets
// (entities はURLを含まない)。
func addURLs(text string, entities []Entity) []Entity {
	spans := urlSpan.FindAllStringIndex(text, -1)
	if len(spans) == 0 {
		return entities
	}
	out := append([]Entity(nil), entities...)
	for _, m := range spans {
		raw := trimTrailingProse(text[m[0]:m[1]])
		href := SafeHTTPURL(raw)
		if href == "" {
			continue
		}
		start := len(utf16.Encode([]rune(text[:m[0]])))
		end := start + len(utf16.Encode([]rune(raw)))
		out = append(out, Entity{Kind: "url", Start: start, End: end, Href: href, Display: raw})
	}
	return out
}

// trailingProse is the sentence punctuation that may follow a URL in prose
// (「…/status/1。」の「。」など)。リンクの先には含めず、本文の文字として残す。
const trailingProse = ".,!?;:。、！？；：…】』」"

// trimTrailingProse drops the prose punctuation at the end of a URL. 閉じ括弧は、
// URL の中に対になる開き括弧が無いときだけ外す (Wikipedia の「…_(曖昧さ回避)」などを残す)。
func trimTrailingProse(raw string) string {
	for {
		trimmed := strings.TrimRight(raw, trailingProse)
		for _, pair := range [][2]string{{"(", ")"}, {"（", "）"}, {"[", "]"}} {
			if strings.HasSuffix(trimmed, pair[1]) && strings.Count(trimmed, pair[0]) < strings.Count(trimmed, pair[1]) {
				trimmed = strings.TrimSuffix(trimmed, pair[1])
			}
		}
		if trimmed == raw {
			return raw
		}
		raw = trimmed
	}
}

func addHashtags(text string, entities []Entity) []Entity {
	matches := hashtagPattern.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return entities
	}
	// どちらも本文の前から順に並ぶので、URLの範囲と UTF-16 の位置は前に進めながら
	// 見る (ハッシュタグごとに頭から数え直すと、長い本文で二乗になる)。
	urls := urlSpan.FindAllStringIndex(text, -1)
	nextURL := 0
	units, counted := 0, 0
	utf16At := func(byteOffset int) int {
		units += utf16Len(text[counted:byteOffset])
		counted = byteOffset
		return units
	}
	// 既にある entity も前から順に見る (互いに重ならない)。
	sorted := append([]Entity(nil), entities...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Start < sorted[j].Start })
	nextEntity := 0
	out := append([]Entity(nil), entities...)
	for _, m := range matches {
		for nextURL < len(urls) && urls[nextURL][1] <= m[2] {
			nextURL++
		}
		if nextURL < len(urls) && m[2] >= urls[nextURL][0] {
			continue // URLの中の # はURLの一部
		}
		tag := text[m[4]:m[5]]
		if strings.IndexFunc(tag, func(r rune) bool { return !unicode.IsDigit(r) }) < 0 || len(tag) > 256 {
			continue // 数字だけのものはハッシュタグにならない
		}
		start := utf16At(m[2])
		end := start + utf16Len(text[m[2]:m[5]])
		for nextEntity < len(sorted) && sorted[nextEntity].End <= start {
			nextEntity++
		}
		if nextEntity < len(sorted) && sorted[nextEntity].Start < end {
			continue // リンクなどと重なる
		}
		out = append(out, Entity{Kind: "hashtag", Start: start, End: end, Display: text[m[2]:m[5]], Tag: tag})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// utf16Len counts the UTF-16 code units of s.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}
