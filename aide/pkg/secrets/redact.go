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
				return a + i, a + i + len(v)
			}
		}
	}
	return a, b
}

func redact(text string) (string, error) {
	if text == "" {
		return text, nil
	}
	hits, err := offline.scan([]byte(text))
	if err != nil {
		return "", err
	}
	if len(hits) == 0 {
		return text, nil
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].start < hits[j].start })
	var out strings.Builder
	end := 0
	for _, h := range hits {
		if h.start < 0 || h.end > len(text) || h.end <= h.start || !utf8.ValidString(text[h.start:h.end]) {
			return "", &RejectionError{"content", h.RuleID}
		}
		if h.start >= end {
			out.WriteString(text[end:h.start])
			out.WriteString(RedactedSecret)
		}
		end = max(end, h.end)
	}
	out.WriteString(text[end:])
	return out.String(), nil
}

// Sanitize edits only explicitly supplied prose fields. Restore every field
// on failure so an unsafe tag or a failed rescan cannot leave a partial edit.
// The first field is the primary content and must remain meaningful.
func Sanitize(record any, fields ...*string) (bool, error) {
	err := Check(record)
	var rejected *RejectionError
	if !errors.As(err, &rejected) || len(fields) == 0 {
		return false, err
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
		value, scanErr := redact(*f)
		if scanErr != nil {
			return false, scanErr
		}
		if i == 0 && value != *f {
			remaining := strings.ReplaceAll(strings.ReplaceAll(value, RedactedSecret, ""), "[REDACTED]", "")
			if strings.IndexFunc(remaining, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
				return false, err
			}
		}
		*f = value
	}
	if err := Check(record); err != nil {
		return false, err
	}
	changed = true
	return true, nil
}
