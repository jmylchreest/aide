package secrets

import (
	"bytes"
	"encoding/base64"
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
func credentialSpan(m *titus.Match, data, secret []byte) (int, int) {
	start, end := maskSpan(m, data, secret)
	if start < 0 || end <= start {
		return start, end
	}
	// The detector can begin anywhere in an inline code span. Preserve a
	// paired closing delimiter even when it follows an option or a key prefix.
	if data[end-1] == '`' && inlineCode(data[:start]) {
		end--
		if end == start {
			return -1, -1
		}
	}
	return start, end
}

// An empty scalar has no credential capture. Never fall back to masking
// its key or the closing brace of an object.
var emptyAssignment = regexp.MustCompile(`^[^:=]+(?:[:=][ \t]*(?:""|'')|":[ \t]*null[}\]]*)$`)

func maskSpan(m *titus.Match, data, secret []byte) (int, int) {
	a, b := int(m.Location.Offset.Start), int(m.Location.Offset.End)
	if a < 0 || b <= a || b > len(data) {
		return -1, -1
	}
	span := data[a:b]
	switch m.RuleID {
	case "aide.generic.auth_block":
		return -1, -1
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
	case "aide.generic.assignment", "aide.generic.prose", "aide.generic.flag", "aide.generic.auth", "aide.generic.basic",
		"np.generic.5", "np.generic.6", "np.generic.11", "np.generic.12", "np.generic.17", "np.http.1", "np.http.2":
		if strings.HasPrefix(m.RuleID, "aide.") && (span[len(span)-1] == '"' || span[len(span)-1] == '\'') && !quotedBoundary(span, data[b:]) {
			return -1, -1
		}
		if m.RuleID == "aide.generic.assignment" && emptyAssignment.Match(span) {
			return a, a
		}
		if (m.RuleID == "aide.generic.auth" || m.RuleID == "aide.generic.basic") && !completeHeaderValue(span) {
			return -1, -1
		}
		if len(secret) > 0 {
			v := secret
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

// An opening quote on a header value must close in the match.
// A partial token could otherwise leave a suffix behind.
func completeHeaderValue(span []byte) bool {
	i := bytes.IndexAny(span, ":=")
	if i < 0 {
		return true
	}
	value := bytes.TrimSpace(span[i+1:])
	if len(value) == 0 || (value[0] != '"' && value[0] != '\'') {
		return true
	}
	return len(value) > 1 && value[len(value)-1] == value[0]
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
	if v[0] == '\r' || v[0] == '\n' || yamlBlock.Match(v) || ambiguousScalar(data, a, start, end) {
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
	return start, end
}

// A rule may start in the middle of DB_PASSWORD or --password.
// Pair the closing delimiter with the opener on the same line.
func inlineCode(prefix []byte) bool {
	line := prefix[bytes.LastIndexByte(prefix, '\n')+1:]
	return bytes.Count(line, []byte("`"))%2 == 1
}

// A plain YAML scalar may include spaces or continue on a more indented
// line. Reject it if the first token cannot account for the whole value.
func ambiguousScalar(data []byte, key, start, end int) bool {
	if !bytes.HasSuffix(bytes.TrimSpace(data[key:start]), []byte(":")) {
		return false
	}
	if data[start] == '!' {
		return true
	}
	tail, rest, _ := bytes.Cut(data[end:], []byte("\n"))
	tail = bytes.TrimSpace(tail)
	if len(tail) > 0 {
		// A reference in a sentence is complete at whitespace. Preserve
		// continuation checks below for genuinely indented YAML values.
		token := data[start:end]
		if token[len(token)-1] == '`' && inlineCode(data[:key]) {
			token = token[:len(token)-1]
		}
		return tail[0] != '#' && !safeReference(token)
	}
	line := data[bytes.LastIndexByte(data[:key], '\n')+1 : key]
	indent := len(line) - len(bytes.TrimLeft(line, " \t"))
	for len(rest) > 0 {
		next, after, _ := bytes.Cut(rest, []byte("\n"))
		rest = after
		if len(bytes.TrimSpace(next)) == 0 {
			continue
		}
		content := bytes.TrimLeft(next, " \t")
		return len(next)-len(content) > indent && content[0] != '#'
	}
	return false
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

type interval struct{ start, end int }
type credentialValues map[string]struct{}

// Apply the same copy policy to both encoded and decoded spellings.
// Always preserve the full detected span for masking.
func (values credentialValues) add(value string, trim bool) {
	if value == "" {
		return
	}
	values[value] = struct{}{}
	if trim {
		if bare := strings.TrimRight(value, ".!?)]}`"); bare != "" {
			values[bare] = struct{}{}
		}
	}
}

func (values credentialValues) collect(text string, hits []Match) bool {
	for _, h := range hits {
		if h.start < 0 || h.end > len(text) || h.end <= h.start {
			return false
		}
		v := text[h.capture.start:h.capture.end]
		if !utf8.ValidString(text[h.start:h.end]) || !utf8.ValidString(v) {
			return false
		}

		quoted := h.capture.start > 0 && (text[h.capture.start-1] == '"' || text[h.capture.start-1] == '\'')
		trim := strings.HasPrefix(h.RuleID, "aide.generic.") && !quoted
		values.add(v, trim)
		// Keep both spellings. Other fields can contain the decoded password
		// even when the only labelled copy was escaped in JSON or a URL.
		decoded, err := decodedCredential(text, h)
		if err != nil || !utf8.ValidString(decoded) || (decoded != "" && strings.TrimSpace(decoded) == "") {
			return false
		}
		values.add(decoded, trim)
	}
	return true
}

func decodedCredential(text string, h Match) (string, error) {
	v := text[h.capture.start:h.capture.end]
	switch h.RuleID {
	case "aide.generic.basic":
		return basicPassword(v)
	case "aide.generic.uri", "kingfisher.uri.1", "np.postgres.1":
		return url.PathUnescape(v)
	case "aide.generic.assignment", "aide.generic.flag", "aide.generic.prose":
		if h.capture.start > 0 && text[h.capture.start-1] == '"' && h.capture.end < len(text) && text[h.capture.end] == '"' && strings.Contains(v, "\\") {
			var plain string
			err := json.Unmarshal([]byte(text[h.capture.start-1:h.capture.end+1]), &plain)
			return plain, err
		}
		if strings.ContainsAny(v, "%+") && inURLQuery([]byte(text[:h.capture.start])) {
			return url.QueryUnescape(v)
		}
	}
	return "", nil
}

// Basic encodes user:password. Only the first colon separates the user,
// and a bearer token must never be interpreted as Basic credentials.
func basicPassword(value string) (string, error) {
	enc := base64.StdEncoding
	if !strings.HasSuffix(value, "=") {
		enc = base64.RawStdEncoding
	}
	raw, err := enc.Strict().DecodeString(value)
	_, password, ok := bytes.Cut(raw, []byte(":"))
	if err != nil || !ok {
		return "", errors.New("invalid Basic credentials")
	}
	return string(password), nil
}

func wordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

// Use the same boundary policy for editable text and the metadata rescan.
func nextCopy(text, value string, pos int) int {
	for pos < len(text) {
		i := strings.Index(text[pos:], value)
		if i < 0 {
			return -1
		}
		pos += i
		before, _ := utf8.DecodeLastRuneInString(text[:pos])
		after, _ := utf8.DecodeRuneInString(text[pos+len(value):])
		if !wordRune(before) && !wordRune(after) {
			return pos
		}
		pos++
	}
	return -1
}

// Direct detections always win. Only additional copies need word boundaries.
func redact(text string, hits []interval, values credentialValues) string {
	for v := range values {
		for pos := nextCopy(text, v, 0); pos >= 0; pos = nextCopy(text, v, pos+1) {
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

// Sanitize masks detections in their source fields and standalone copies
// across the record. Stage edits until all fields pass validation.
func Sanitize(record any, fields ...*string) (bool, error) {
	docs, err := inspect(record)
	var rejection *RejectionError
	if !errors.As(err, &rejection) || len(fields) == 0 {
		return false, err
	}
	values := make(credentialValues)
	edits := make(map[*string]string, len(fields))
	for _, f := range fields {
		edits[f] = *f
	}
	for _, doc := range docs {
		if len(doc.hits) == 0 {
			continue
		}
		if _, ok := edits[doc.ptr]; !ok || !values.collect(doc.text, doc.hits) {
			return false, err
		}
	}
	for _, doc := range docs {
		text := doc.text
		if _, ok := edits[doc.ptr]; ok {
			spans := make([]interval, 0, len(doc.hits))
			for _, h := range doc.hits {
				spans = append(spans, interval{h.start, h.end})
			}
			text = redact(text, spans, values)
			// Replacing a non-string JSON value with a bare marker corrupts
			// the document. Reject any edit that breaks a valid object or array.
			if text != doc.text {
				original := strings.TrimSpace(doc.text)
				if (strings.HasPrefix(original, "{") || strings.HasPrefix(original, "[")) && json.Valid([]byte(original)) && !json.Valid([]byte(text)) {
					return false, err
				}
			}
			if doc.ptr == fields[0] && text != doc.text {
				remaining := strings.ReplaceAll(strings.ReplaceAll(text, RedactedSecret, ""), "[REDACTED]", "")
				if strings.IndexFunc(remaining, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
					return false, err
				}
			}
			edits[doc.ptr] = text
		}
		// The detector cannot recognise a standalone copy in immutable metadata.
		for v := range values {
			if nextCopy(text, v, 0) >= 0 {
				return false, err
			}
		}
		if text != doc.text {
			hits, scanErr := offline.scan([]byte(text))
			if scanErr != nil {
				return false, scanErr
			}
			if len(hits) > 0 {
				return false, &RejectionError{doc.name, hits[0].RuleID}
			}
		}
	}
	for f, text := range edits {
		*f = text
	}
	return true, nil
}
