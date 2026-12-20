package secrets

import (
	"bytes"
	"regexp"
	"unicode"

	"mvdan.cc/sh/v3/syntax"
)

// Titus's curl rule may match the command up to its last user option,
// whereas AIDE's candidate rule matches each option separately.
var userOption = regexp.MustCompile(`(?:^|[ \t])(?:--user(?:[ \t]+|=)|-u[ \t]*)`)

func userPasswordSpan(data []byte, a, b int) (int, int) {
	options := userOption.FindAllIndex(data[a:b], -1)
	if len(options) == 0 {
		return -1, -1
	}
	start := a + options[len(options)-1][1]
	if b < len(data) && !unicode.IsSpace(rune(data[b])) {
		if data[b] != '`' || !inlineCode(data[:a]) {
			return -1, -1
		}
	}
	if b > start && data[b-1] == '`' && inlineCode(data[:a]) {
		b--
	}
	arg := data[start:b]
	// Parse only this candidate. A truncated quote or escape at whitespace
	// must fail closed. Never expand variables or evaluate substitutions.
	for word, err := range syntax.NewParser().WordsSeq(bytes.NewReader(arg)) {
		if err != nil || word.Pos().Offset() != 0 || int(word.End().Offset()) != len(arg) {
			return -1, -1
		}
		return passwordPart(arg, start, word.Parts)
	}
	return -1, -1
}

func passwordPart(arg []byte, base int, parts []syntax.WordPart) (int, int) {
	colon := bytes.IndexByte(arg, ':')
	if colon < 0 || bytes.ContainsRune(arg, '\\') {
		return -1, -1
	}
	start, end := colon+1, len(arg)
	// Accept a single user:password word or a quoted password after a
	// literal user:. Other concatenations have no reliable single span.
	switch len(parts) {
	case 1:
	case 2:
		if _, ok := parts[0].(*syntax.Lit); !ok || int(parts[0].End().Offset()) != start {
			return -1, -1
		}
	default:
		return -1, -1
	}
	last := parts[len(parts)-1]
	switch q := last.(type) {
	case *syntax.SglQuoted:
		if q.Dollar {
			return -1, -1
		}
	case *syntax.DblQuoted:
		if q.Dollar {
			return -1, -1
		}
	case *syntax.Lit, *syntax.ParamExp:
		if len(parts) == 2 && !safeReference(arg[start:]) {
			return -1, -1
		}
	default:
		return -1, -1
	}
	if arg[0] == '"' || arg[0] == '\'' {
		end--
	} else if start < end && (arg[start] == '"' || arg[start] == '\'') {
		start++
		end--
	}
	if start >= end {
		return -1, -1
	}
	return base + start, base + end
}
