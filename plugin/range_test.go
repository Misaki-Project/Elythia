package plugin

import "testing"

func TestParseByteRange(t *testing.T) {
	for _, tc := range []struct {
		name   string
		header string
		want   ByteRange
		ok     bool
	}{
		{"empty means whole", "", ByteRange{0, -1}, true},
		{"open ended", "bytes=100-", ByteRange{100, -1}, true},
		{"closed", "bytes=0-1", ByteRange{0, 1}, true},
		{"single byte", "bytes=5-5", ByteRange{5, 5}, true},
		{"spaces around", "  bytes=7-9 ", ByteRange{7, 9}, true},
		{"suffix", "bytes=-500", ByteRange{}, false},
		{"multiple", "bytes=0-1,5-9", ByteRange{}, false},
		{"reversed", "bytes=9-1", ByteRange{}, false},
		{"other unit", "items=0-1", ByteRange{}, false},
		{"no dash", "bytes=5", ByteRange{}, false},
		{"sign", "bytes=+1-2", ByteRange{}, false},
		{"inner space", "bytes=1- 2", ByteRange{}, false},
		{"overflow", "bytes=99999999999999999999-", ByteRange{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseByteRange(tc.header)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("ParseByteRange(%q) = %+v, %v; want %+v, %v", tc.header, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestByteRangeLimitAndHeader(t *testing.T) {
	for _, tc := range []struct {
		name   string
		in     ByteRange
		n      int64
		want   ByteRange
		header string
	}{
		{"open ended is capped", ByteRange{100, -1}, 10, ByteRange{100, 109}, "bytes=100-109"},
		{"long is capped", ByteRange{0, 1000}, 10, ByteRange{0, 9}, "bytes=0-9"},
		{"short stays", ByteRange{0, 4}, 10, ByteRange{0, 4}, "bytes=0-4"},
		{"exact stays", ByteRange{0, 9}, 10, ByteRange{0, 9}, "bytes=0-9"},
		{"no limit", ByteRange{3, -1}, 0, ByteRange{3, -1}, "bytes=3-"},
		{"overflow stays", ByteRange{1<<63 - 5, -1}, 10, ByteRange{1<<63 - 5, -1}, "bytes=9223372036854775803-"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.in.Limit(tc.n)
			if got != tc.want {
				t.Fatalf("Limit(%d) = %+v; want %+v", tc.n, got, tc.want)
			}
			if h := got.Header(); h != tc.header {
				t.Fatalf("Header() = %q; want %q", h, tc.header)
			}
		})
	}
}

func TestMediaURLWithoutHostSupport(t *testing.T) {
	if _, err := MediaURL(plainRequest{}, "/v", MaxMediaURLTTL); err != ErrMediaURLUnavailable {
		t.Fatalf("MediaURL on a request without the extension = %v; want ErrMediaURLUnavailable", err)
	}
}
