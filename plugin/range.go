package plugin

import (
	"strconv"
	"strings"
)

// ByteRange is the single byte range of an HTTP Range header (#153)。
//
// 動画のように大きなものを一括で返さず、ブラウザが求めた部分だけを返すときに
// 使う。ブラウザの動画の再生は、必要になった位置を Range で順に取りに来る。
type ByteRange struct {
	// Start is the first byte, counted from 0.
	Start int64
	// End is the last byte, inclusive. -1 means the end of the resource
	// (`bytes=N-`)。
	End int64
}

// ParseByteRange parses a Range header of one range, `bytes=N-` or
// `bytes=N-M`. An empty header means the whole resource (`bytes=0-`).
//
// 末尾からの範囲 (`bytes=-N`) と複数の範囲は ok=false を返す。ブラウザの動画の
// 再生はどちらも使わないので、受けずに 416 を返せばよい。
func ParseByteRange(header string) (ByteRange, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return ByteRange{Start: 0, End: -1}, true
	}
	spec, ok := strings.CutPrefix(header, "bytes=")
	if !ok || strings.Contains(spec, ",") {
		return ByteRange{}, false
	}
	first, last, ok := strings.Cut(strings.TrimSpace(spec), "-")
	if !ok || first == "" {
		return ByteRange{}, false
	}
	start, ok := parseRangeInt(first)
	if !ok {
		return ByteRange{}, false
	}
	if last == "" {
		return ByteRange{Start: start, End: -1}, true
	}
	end, ok := parseRangeInt(last)
	if !ok || end < start {
		return ByteRange{}, false
	}
	return ByteRange{Start: start, End: end}, true
}

// parseRangeInt accepts only ASCII digits, so that "+1" or " 1" are rejected.
func parseRangeInt(s string) (int64, bool) {
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}

// Limit returns r shortened to at most n bytes. n must be positive.
//
// 1回の応答の大きさに上限を付けるのに使う。ブラウザは返ってきた範囲
// (Content-Range) を見て、続きをまた取りに来る。
func (r ByteRange) Limit(n int64) ByteRange {
	if n <= 0 {
		return r
	}
	last := r.Start + n - 1
	if last < r.Start {
		// 桁あふれ。上限を付けられないほど大きな Start はそのまま返す。
		return r
	}
	if r.End < 0 || r.End > last {
		r.End = last
	}
	return r
}

// Header returns the Range header value for r, to forward to the source.
func (r ByteRange) Header() string {
	if r.End < 0 {
		return "bytes=" + strconv.FormatInt(r.Start, 10) + "-"
	}
	return "bytes=" + strconv.FormatInt(r.Start, 10) + "-" + strconv.FormatInt(r.End, 10)
}

// ContentRange marks a [Blob] as one part of a larger resource (#153)。
//
// これを付けた Blob は 206 Partial Content で返り、`Content-Range:
// bytes <Start>-<Start+len(Body)-1>/<Total>` と `Accept-Ranges: bytes` が
// 付く。Body は空にできず、Start+len(Body) は Total を超えられない
// (超えたら本体は 500 を返す)。
type ContentRange struct {
	// Start is the position of the first byte of Body in the whole resource.
	Start int64
	// Total is the size of the whole resource.
	Total int64
}
