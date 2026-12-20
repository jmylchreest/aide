package secrets

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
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
		if strings.HasPrefix(m.RuleID, "aide.") && (span[len(span)-1] == '"' || span[len(span)-1] == '\'') && !quotedBoundary(span, data[b:]) {
			return -1, -1
		}
		if len(m.Groups) == 1 && len(m.Groups[0]) > 0 {
			v := m.Groups[0]
			// An unmatched opening quote can hide a multiline value.
			if (m.RuleID == "aide.generic.assignment" || m.RuleID == "aide.generic.flag") && (v[0] == '"' || v[0] == '\'') && bytes.HasSuffix(span, v) {
				return -1, -1
			}
			if i := bytes.LastIndex(span, v); i >= 0 {
				if strings.HasPrefix(m.RuleID, "aide.") {
					return contextualSpan(data, a, b, a+i, a+i+len(v))
				}
				return a + i, a + i + len(v)
			}
		}
	}
	return a, b
}

var yamlBlock = regexp.MustCompile(`^[|>][+-]?[1-9]?[+-]?$`)

// Quoted captures exclude the closing quote. A shell can append more
// characters to that same argument, so check beyond the entire match.
func quotedBoundary(span, tail []byte) bool {
	if len(tail) == 0 || unicode.IsSpace(rune(tail[0])) {
		return true
	}
	// Allow closing delimiters and separators in structured records.
	if !strings.ContainsRune(",;}])", rune(tail[0])) {
		return false
	}
	if len(tail) == 1 || unicode.IsSpace(rune(tail[1])) {
		return true
	}
	// A compact object may continue with another key. In shell arguments
	// a comma followed by another quoted fragment is still one value.
	key, _, ok := bytes.Cut(span, []byte(":"))
	return ok && !bytes.ContainsAny(key, "= \t") && strings.ContainsRune("\"'}],", rune(tail[1]))
}

func contextualSpan(data []byte, a, b, start, end int) (int, int) {
	if end < b {
		return start, end
	}
	v := data[start:end]
	// Newlines, YAML tags and block indicators can put the actual value outside the match.
	if v[0] == '\r' || v[0] == '\n' || yamlBlock.Match(v) || (v[0] == '!' && bytes.HasSuffix(bytes.TrimSpace(data[a:start]), []byte(":"))) {
		return -1, -1
	}
	if len(v) == 1 && (v[0] == '&' || v[0] == '#') {
		if inURLQuery(data[:a]) {
			return start, start
		}
		return -1, -1
	}
	if ambiguousEnd(data, a, b) {
		return -1, -1
	}
	// Keep paired Markdown delimiters out of the credential and its copies.
	if a > 0 && data[a-1] == '`' && len(v) > 1 && v[len(v)-1] == '`' {
		end--
	}
	return start, end
}

func inURLQuery(before []byte) bool {
	prefix := before[bytes.LastIndexAny(before, " \t\r\n\"'")+1:]
	scheme, rest, ok := bytes.Cut(prefix, []byte("://"))
	return ok && len(scheme) > 0 && bytes.ContainsRune(rest, '?') && !bytes.ContainsRune(rest, '#')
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
		return !inURLQuery(data[:a])
	case ',', ';', '\'', '"':
		return b+1 < len(data) && !unicode.IsSpace(rune(data[b+1]))
	}
	return false
}

// Exact values must be removed everywhere. A punctuation-stripped
// alternative is only evidence of a copy when it stands on its own.
type credentialValues map[string]bool

func (values credentialValues) add(value string, exact bool) {
	if value != "" {
		values[value] = exact || values[value]
	}
}

func collectValues(text string, hits []Match) (credentialValues, bool) {
	values := make(credentialValues)
	for _, h := range hits {
		if h.start < 0 || h.end > len(text) || h.end <= h.start {
			return nil, false
		}
		v := text[h.start:h.end]
		if !utf8.ValidString(v) {
			return nil, false
		}
		values.add(v, true)
		quoted := h.start > 0 && (text[h.start-1] == '"' || text[h.start-1] == '\'')
		if strings.HasPrefix(h.RuleID, "aide.generic.") && !quoted {
			values.add(strings.TrimRight(v, ".!?)]}`"), false)
		}
		// Keep both spellings. Other fields can contain the decoded password
		// even when the only labelled copy was escaped in JSON or a URL.
		decoded, err := decodedCredential(text, h)
		if err != nil || !utf8.ValidString(decoded) || (decoded != "" && strings.TrimSpace(decoded) == "") {
			return nil, false
		}
		values.add(decoded, true)
	}
	return values, true
}

func decodedCredential(text string, h Match) (string, error) {
	v := text[h.start:h.end]
	switch h.RuleID {
	case "aide.generic.uri", "kingfisher.uri.1", "np.postgres.1":
		return url.PathUnescape(v)
	case "aide.generic.assignment", "aide.generic.flag", "aide.generic.prose":
		if h.start > 0 && text[h.start-1] == '"' && h.end < len(text) && text[h.end] == '"' && strings.Contains(v, "\\") {
			var plain string
			err := json.Unmarshal([]byte(text[h.start-1:h.end+1]), &plain)
			return plain, err
		}
		if strings.ContainsAny(v, "%+") && inURLQuery([]byte(text[:h.start])) {
			return url.QueryUnescape(v)
		}
	}
	return "", nil
}

func wordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

// Use the same boundary policy for editable text and the metadata rescan.
func nextCopy(text, value string, pos int, exact bool) int {
	for pos < len(text) {
		i := strings.Index(text[pos:], value)
		if i < 0 {
			return -1
		}
		pos += i
		if exact {
			return pos
		}
		before, _ := utf8.DecodeLastRuneInString(text[:pos])
		after, _ := utf8.DecodeRuneInString(text[pos+len(value):])
		if !wordRune(before) && !wordRune(after) {
			return pos
		}
		pos++
	}
	return -1
}

// Search all editable fields, including those that precede the labelled
// credential. Merge overlapping occurrences before inserting placeholders.
func redact(text string, values credentialValues) string {
	type interval struct{ start, end int }
	var hits []interval
	for v, exact := range values {
		for pos := nextCopy(text, v, 0, exact); pos >= 0; pos = nextCopy(text, v, pos+1, exact) {
			hits = append(hits, interval{pos, pos + len(v)})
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
	values, ok := collectValues(text, hits)
	if !ok {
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
	for v, exact := range values {
		if nextCopy(remaining, v, 0, exact) >= 0 {
			return false, err
		}
	}
	changed = true
	return true, nil
}
