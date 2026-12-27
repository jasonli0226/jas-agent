package jsonschema

import (
	"net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	uuidRe      = regexp.MustCompile(`^(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	uriSchemeRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
	// emailDomainRe wants a dotted hostname: ParseAddress takes a bare "b"
	// and any label characters, including a leading or trailing hyphen.
	emailDomainRe = regexp.MustCompile(`^(?i)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// dateTimeRe pins the RFC 3339 shape: time.Parse also takes a one-digit
	// hour and a comma before fractional seconds.
	dateTimeRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[Tt]\d{2}:\d{2}:\d{2}(\.\d+)?([Zz]|[+-]\d{2}:\d{2})$`)
)

// formatCheckers are the only format names a schema may use; any other name
// is a compile error rather than an annotation, so a schema never validates
// less than it says.
var formatCheckers = map[string]func(string) bool{
	"date-time": isDateTime,
	"date":      func(s string) bool { return parses(time.DateOnly, s) },
	"time":      func(s string) bool { return isDateTime("2000-01-01T" + s) },
	"email":     isEmail,
	"uuid":      uuidRe.MatchString,
	"uri":       isURI,
	"ipv4": func(s string) bool {
		a, err := netip.ParseAddr(s)
		return err == nil && a.Is4()
	},
	"ipv6": func(s string) bool {
		a, err := netip.ParseAddr(s)
		return err == nil && a.Is6() && a.Zone() == ""
	},
}

// parses upper-cases s because RFC 3339 allows a lowercase "t" and "z" and
// Go's layouts do not. Go rejects a leap second (":60").
func parses(layout, s string) bool {
	_, err := time.Parse(layout, strings.ToUpper(s))
	return err == nil
}

// isDateTime adds the offset range check RFC 3339 needs: Go accepts an
// offset hour of 24 and minute of 60.
func isDateTime(s string) bool {
	if !dateTimeRe.MatchString(s) || !parses(time.RFC3339Nano, s) {
		return false
	}
	if n := len(s); n >= 6 && (s[n-6] == '+' || s[n-6] == '-') {
		return s[n-5:n-3] <= "23" && s[n-2:] <= "59"
	}
	return true
}

// isEmail accepts a bare ASCII address only: ParseAddress also takes display
// names, comments and angle brackets, which a round trip to the same string
// rules out, and non-ASCII, which belongs to "idn-email".
func isEmail(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > '~' {
			return false
		}
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Name != "" || a.Address != s {
		return false
	}
	return emailDomainRe.MatchString(s[strings.LastIndexByte(s, '@')+1:])
}

// isURI requires an absolute RFC 3986 URI: url.Parse alone accepts spaces,
// control characters, non-ASCII and the characters RFC 3986 never allows.
func isURI(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] > '~' || strings.IndexByte(`<>"{}|\^`+"`", s[i]) >= 0 {
			return false
		}
	}
	if !uriSchemeRe.MatchString(s) {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && u.IsAbs()
}

func compileFormat(_ *compiler, n *node, raw any, ptr string) error {
	name, ok := raw.(string)
	if !ok {
		return compileErr(ptr, `"format" must be a string`)
	}
	check, ok := formatCheckers[name]
	if !ok {
		return compileErr(ptr, "unsupported format %q", name)
	}
	n.format, n.formatCheck = name, check
	return nil
}
