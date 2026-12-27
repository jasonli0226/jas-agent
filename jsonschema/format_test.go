package jsonschema

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestFormat_Checkers(t *testing.T) {
	tests := []struct {
		format         string
		valid, invalid []string
	}{
		{"date-time",
			[]string{"2026-12-25T10:00:00Z", "2026-12-25t10:00:00z", "2026-12-25T10:00:00.123+08:00"},
			[]string{"2026-12-25T10:00:00", "2026-12-25 10:00:00Z", "2026-12-25T23:59:60Z", "2026-13-01T00:00:00Z", "2026-12-25T10:00:00+24:00", "2026-12-25T10:00:00-23:60", "", "2026-12-25T1:00:00Z", "2026-12-25T10:00:00,5Z"}},
		{"date",
			[]string{"2026-02-28"},
			[]string{"2026-02-30", "2026-2-1", "2026-02-28T00:00:00Z"}},
		{"time",
			[]string{"10:00:00Z", "10:00:00.5-05:00", "10:00:00z", "10:00:00+23:59"},
			[]string{"10:00:00", "24:00:00Z", "10:00:00+24:00", "1:00:00Z", "10:00:00,1z"}},
		{"email",
			[]string{"a@b.co", "a.b+c@x-y.example.org", "A@B.CO"},
			[]string{"Joe <a@b.co>", "<a@b.co>", "a@b.co (c)", `"a b"@c.co`, "a", "a@b", "é@b.co", "a@bé.co", "a@-b.co", "a@b-.co", "a@b..co", "a@.b.co", "a@b.co."}},
		{"uuid",
			[]string{"123e4567-e89b-12d3-a456-426614174000", "123E4567-E89B-12D3-A456-426614174000"},
			[]string{"123e4567e89b12d3a456426614174000", "123e4567-e89b-12d3-a456-42661417400"}},
		{"uri",
			[]string{"https://x.io/a?b=c", "urn:isbn:123"},
			[]string{"/relative", "https://x.io/a b", "https://x.io/é", "1http://x", "https://x.io/\x01", "http://x/a|b", "http://x/{a}", `http://x/a\b`, "http://x/a^b", "http://x/`a`", `http://x/"a"`, "http://x/<a>"}},
		{"ipv4",
			[]string{"1.2.3.4"},
			[]string{"::1", "1.2.3", "01.2.3.4", "::ffff:1.2.3.4"}},
		{"ipv6",
			[]string{"::1", "::ffff:1.2.3.4"},
			[]string{"1.2.3.4", "fe80::1%eth0"}},
	}
	for _, tc := range tests {
		t.Run(tc.format, func(t *testing.T) {
			s := mustCompile(t, `{"format":"`+tc.format+`"}`)
			for _, in := range tc.valid {
				if errs := s.Validate(in); len(errs) != 0 {
					t.Errorf("%q should be a valid %s, got %v", in, tc.format, errs)
				}
			}
			for _, in := range tc.invalid {
				errs := s.Validate(in)
				if len(errs) == 0 {
					t.Errorf("%q should be an invalid %s", in, tc.format)
					continue
				}
				assert.Contains(t, errs[0].Message, `does not match format "`+tc.format+`"`)
			}
		})
	}
}

func TestFormat_CoversEveryChecker(t *testing.T) {
	want := []string{"date", "date-time", "email", "ipv4", "ipv6", "time", "uri", "uuid"}
	assert.Eq(t, strings.Join(slices.Sorted(maps.Keys(formatCheckers)), ","), strings.Join(want, ","))
}

func TestFormat_UnknownName(t *testing.T) {
	for _, name := range []string{"hostname", "uri-reference", "regex", "json-pointer", "iri"} {
		_, err := Compile([]byte(`{"format":"` + name + `"}`))
		if err == nil {
			t.Fatalf("format %q should not compile", name)
		}
		assert.Contains(t, err.Error(), `#: unsupported format "`+name+`"`)
	}
}
