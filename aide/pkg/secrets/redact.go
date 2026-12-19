package secrets

import (
	"bytes"
	"errors"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/praetorian-inc/titus"
)

const RedactedSecret = "[REDACTED-SECRET]"

func placeholder(s string) bool { return s == RedactedSecret || s == "[REDACTED]" }

var uriPassword = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*://[^\s/@:]*:([^\s/@]+)@`)
var privateBlock = regexp.MustCompile(`(?s)^-----BEGIN ((?:[A-Z0-9]+ )*PRIVATE KEY)-----.*?-----END ((?:[A-Z0-9]+ )*PRIVATE KEY)-----`)

// Titus offsets cover the full match. Only narrow them for rules whose
// capture layout is known. Provider-specific tokens otherwise lose the whole
// match so no part of an unfamiliar credential survives.
func credentialSpan(m *titus.Match, data []byte) (int, int) {
	a, b := int(m.Location.Offset.Start), int(m.Location.Offset.End)
	if a < 0 || b <= a || b > len(data) {
		return -1, -1
	}
	span := data[a:b]
	switch m.RuleID {
	case "aide.generic.privatekey":
		// Never mask a PEM header alone and leave the key material behind.
		loc := privateBlock.FindSubmatchIndex(data[a:])
		if loc == nil || !bytes.Equal(data[a+loc[2]:a+loc[3]], data[a+loc[4]:a+loc[5]]) {
			return -1, -1
		}
		return a, a + loc[1]
	case "np.postgres.1", "kingfisher.uri.1", "aide.generic.uri":
		if loc := uriPassword.FindSubmatchIndex(span); loc != nil {
			return a + loc[2], a + loc[3]
		}
	case "aide.generic.assignment", "aide.generic.prose", "aide.generic.flag", "aide.generic.auth",
		"np.generic.5", "np.generic.6", "np.generic.11", "np.generic.12", "np.http.1", "np.http.2":
		if len(m.Groups) == 1 && len(m.Groups[0]) > 0 {
			v := m.Groups[0]
			// An unmatched opening quote can hide a multiline value.
			if (m.RuleID == "aide.generic.assignment" || m.RuleID == "aide.generic.flag") && (v[0] == '"' || v[0] == '\'') && bytes.HasSuffix(span, v) {
				return -1, -1
			}
			if i := bytes.LastIndex(span, v); i >= 0 {
				if strings.HasPrefix(m.RuleID, "aide.") && i+len(v) == len(span) && ambiguousEnd(data, a, b) {
					return -1, -1
				}
				return a + i, a + i + len(v)
			}
		}
	}
	return a, b
}

// A delimiter can be part of an unquoted password. Only treat & and #
// as URL separators inside the query of the current URL.
func ambiguousEnd(data []byte, a, b int) bool {
	if data[b-1] == '\\' {
		return true
	}
	if b == len(data) {
		return false
	}
	switch data[b] {
	case '&', '#':
		prefix := data[bytes.LastIndexAny(data[:a], " \t\r\n\"'")+1 : a]
		scheme, rest, ok := bytes.Cut(prefix, []byte("://"))
		return !ok || len(scheme) == 0 || !bytes.ContainsRune(rest, '?') || bytes.ContainsRune(rest, '#')
	case ',', ';', '\'', '"':
		return b+1 < len(data) && !unicode.IsSpace(rune(data[b+1]))
	}
	return false
}

// Search all editable fields, including those that precede the labelled
// credential. Merge overlapping occurrences before inserting placeholders.
func redact(text string, values map[string]struct{}) string {
	type interval struct{ start, end int }
	var hits []interval
	for v := range values {
		for pos := 0; pos < len(text); {
			i := strings.Index(text[pos:], v)
			if i < 0 {
				break
			}
			pos += i
			hits = append(hits, interval{pos, pos + len(v)})
			pos++
		}
	}
	if len(hits) == 0 {
		return text
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].start < hits[j].start })
	var out strings.Builder
	end := 0
	for _, h := range hits {
		if h.start >= end {
			out.WriteString(text[end:h.start])
			out.WriteString(RedactedSecret)
		}
		end = max(end, h.end)
	}
	out.WriteString(text[end:])
	return out.String()
}

// Sanitize edits only explicitly supplied prose fields. Restore every field
// on failure so an unsafe tag or a failed rescan cannot leave a partial edit.
// The first field is the primary content and must remain meaningful.
func Sanitize(record any, fields ...*string) (bool, error) {
	text, hits, err := inspect(record)
	var rejected *RejectionError
	if !errors.As(err, &rejected) || len(fields) == 0 {
		return false, err
	}
	values := make(map[string]struct{})
	for _, h := range hits {
		if h.start < 0 || h.end > len(text) || h.end <= h.start || !utf8.ValidString(text[h.start:h.end]) {
			return false, err
		}
		values[text[h.start:h.end]] = struct{}{}
	}
	originals := make([]string, len(fields))
	for i, f := range fields {
		originals[i] = *f
	}
	changed := false
	defer func() {
		if !changed {
			for i, f := range fields {
				*f = originals[i]
			}
		}
	}()
	for i, f := range fields {
		value := redact(*f, values)
		if i == 0 && value != *f {
			remaining := strings.ReplaceAll(strings.ReplaceAll(value, RedactedSecret, ""), "[REDACTED]", "")
			if strings.IndexFunc(remaining, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
				return false, err
			}
		}
		*f = value
	}
	remaining, _, scanErr := inspect(record)
	if scanErr != nil {
		return false, scanErr
	}
	// Structural fields cannot be rewritten, even for an unlabelled copy.
	for v := range values {
		if strings.Contains(remaining, v) {
			return false, err
		}
	}
	changed = true
	return true, nil
}
