// Package secrets detects credentials without returning matched text or surrounding context.
package secrets

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/praetorian-inc/titus"
	"github.com/praetorian-inc/titus/pkg/matcher"
	"github.com/praetorian-inc/titus/pkg/rule"
)

type Match struct {
	// Byte ranges only. The mask can cover a complete provider match,
	// while capture identifies the credential to find in other fields.
	capture                      interval
	start, end                   int
	RuleID, RuleName, Validation string
	Line, Column                 int
	Valid                        bool
}

type Scanner struct {
	engine     *titus.Scanner
	local      matcher.Matcher
	localCount int
	groups     map[string]string
}

func secretGroups(rules []*titus.Rule) map[string]string {
	groups := make(map[string]string)
	for _, r := range rules {
		if r.SecretGroup != "" {
			groups[r.ID] = r.SecretGroup
		}
	}
	return groups
}

// New creates a scanner for findings. Only explicit file scans may enable validation.
func New(validate bool) (*Scanner, error) {
	rules, localRules, err := loadRules()
	if err != nil {
		return nil, err
	}
	// WithRules replaces the complete set. Include the provider rules loaded above.
	options := []titus.Option{titus.WithRules(rules)}
	if validate {
		options = append(options, titus.WithValidation())
	}
	s, err := titus.NewScanner(options...)
	if err != nil {
		return nil, errors.New("secret scanner unavailable")
	}
	local, err := newLocalMatcher(localRules, nil)
	if err != nil {
		_ = s.Close()
		return nil, errors.New("local credential matcher unavailable")
	}
	return &Scanner{engine: s, local: local, localCount: len(localRules), groups: secretGroups(append(rules, localRules...))}, nil
}
func (s *Scanner) Close() error { return errors.Join(s.engine.Close(), s.local.Close()) }

// RuleCount includes the command parser, which runs outside Titus.
func (s *Scanner) RuleCount() int { return s.engine.RuleCount() + s.localCount + 1 }

//go:embed rules/*.yml
var custom embed.FS

var reference = regexp.MustCompile(`(?i)^(?:\$[a-z_][a-z0-9_]*|\$\{[a-z_][a-z0-9_]*\}|process\.env\.[a-z_][a-z0-9_]*|<[^>]+>|\[redacted\]|\*+|(?:op|vault|secret)://.+)$`)

func safeReference(value []byte) bool {
	return placeholder(string(value)) || reference.Match(value)
}

func (s *Scanner) Scan(ctx context.Context, data []byte) ([]Match, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, err := s.engine.ScanBytesWithContext(ctx, data)
	if err != nil {
		return nil, errors.New("secret scan failed")
	}
	raw, err = withLocalMatches(s.local, raw, data)
	if err != nil {
		return nil, errors.New("local credential scan failed")
	}
	return distinctMatches(safeMatches(raw, data, s.groups)), ctx.Err()
}

// The assignment rule starts at "token" inside GitHub's id-token permission.
// Keep the exception local to that key and the literal permission level.
var idTokenPermission = regexp.MustCompile(`^id-token:[ \t]+write$`)

func isIDTokenPermission(data []byte, m *titus.Match, complete bool) bool {
	key, end := int(m.Location.Offset.Start)-len("id-"), int(m.Location.Offset.End)
	if key < 0 || end <= key || end > len(data) {
		return false
	}
	if key > 0 && !strings.ContainsRune(" \t\r\n`{,", rune(data[key-1])) {
		return false
	}
	rawEnd := end
	if data[end-1] == '`' && inlineCode(data[:key]) {
		end--
	} else if data[end-1] == ':' && end < len(data) && data[end] == ' ' {
		// The C# publishing blueprint introduces a step after the permission.
		end--
	}
	if !idTokenPermission.Match(data[key:end]) {
		return false
	}
	// Only allow trailing text in the same sentence. A YAML scalar may
	// contain spaces or continue on a more indented line.
	if complete {
		return true
	}
	line := bytes.TrimSpace(data[bytes.LastIndexByte(data[:key], '\n')+1 : key])
	tail, _, _ := bytes.Cut(data[rawEnd:], []byte("\n"))
	if len(line) == 0 || bytes.Equal(line, []byte("-")) || len(bytes.TrimSpace(tail)) == 0 {
		return false
	}
	return !ambiguousEnd(data, key, rawEnd)
}

func safeMatches(raw []*titus.Match, data []byte, groups map[string]string) []Match {
	hits := curlMatches(data)

	// The portable Titus matcher supplies byte offsets without source positions.
	var newlines []int
	if len(raw) > 0 {
		for i, b := range data {
			if b == '\n' {
				newlines = append(newlines, i)
			}
		}
	}
	for _, m := range raw {
		// Only exempt a complete reference. An ambiguous suffix may still
		// contain part of a credential.
		secret := matcher.SecretCapture(m, groups[m.RuleID])
		start, end := credentialSpan(m, data, secret)
		if m.RuleID == "aide.generic.assignment" && isIDTokenPermission(data, m, start >= 0) {
			continue
		}
		capture := interval{start, end}
		// For an unfamiliar layout mask the whole match, but use the rule's
		// secret capture for repeated values. Never retain the bytes in Match.
		if start >= 0 && end > start && len(secret) > 0 && m.RuleID != "aide.generic.privatekey" {
			if at := bytes.LastIndex(data[start:end], secret); at >= 0 {
				capture = interval{start + at, start + at + len(secret)}
			}
		}
		if start >= 0 && start == end {
			continue // Empty query parameter.
		}
		if start >= 0 {
			v := data[capture.start:capture.end]
			if placeholder(string(v)) || strings.HasPrefix(m.RuleID, "aide.") && reference.Match(v) {
				continue
			}
		}
		p := m.Location.Source.Start
		if p.Line == 0 {
			start := int(m.Location.Offset.Start)
			before := sort.SearchInts(newlines, start)
			p.Line, p.Column = before+1, start+1
			if before > 0 {
				p.Column = start - newlines[before-1]
			}
		}
		hit := Match{RuleID: m.RuleID, RuleName: m.RuleName, Line: p.Line, Column: p.Column}
		if v := m.ValidationResult; v != nil {
			hit.Validation = string(v.Status)
			hit.Valid = v.Status == titus.StatusValid
		}
		hit.start, hit.end, hit.capture = start, end, capture
		hits = append(hits, hit)
	}
	return hits
}

// Keep distinct secrets on the same line. Only collapse identical ranges for
// display, after giving the provider-specific detector precedence.
func distinctMatches(hits []Match) []Match {
	seen := map[[2]int]int{}
	out := hits[:0]
	for _, h := range hits {
		if h.start < 0 {
			out = append(out, h)
			continue
		}
		key := [2]int{h.start, h.end}
		if i, ok := seen[key]; ok {
			if strings.HasPrefix(out[i].RuleID, "aide.") {
				out[i] = h
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, h)
	}
	return out
}

// Titus normally picks one winner per shared value across a blob.
// Context rules need every occurrence, even when a provider rule finds
// the same bytes elsewhere. Only deduplicate by location for display.
func withLocalMatches(local matcher.Matcher, raw []*titus.Match, data []byte) ([]*titus.Match, error) {
	extra, err := local.Match(data)
	return append(raw, extra...), err
}

func loadRules() ([]*titus.Rule, []*titus.Rule, error) {
	builtins, err := titus.LoadBuiltinRules()
	if err != nil {
		return nil, nil, errors.New("cannot load built-in secret rules")
	}
	extra, err := rule.NewLoaderWithFS(custom).LoadBuiltinRules()
	if err != nil || len(extra) == 0 {
		return nil, nil, errors.New("cannot load AIDE secret rules")
	}
	// The built-in curl user regex can span unrelated commands and skip
	// quoted or continued arguments. Both scan paths use curlMatches instead.
	builtins = slices.DeleteFunc(builtins, func(r *titus.Rule) bool { return r.ID == "kingfisher.curl.1" })
	return builtins, extra, nil
}

// The high-level Titus scanner silently skips timed-out rules. For persistence
// use its local matcher directly, fail on warnings and discard any retry queue
// and disabled rules before the next request.
type guardScanner struct {
	groups   map[string]string
	mu       sync.Mutex
	engine   matcher.Matcher
	local    matcher.Matcher
	warned   atomic.Bool
	timedOut atomic.Bool
}

var offline guardScanner

func (g *guardScanner) scan(data []byte) ([]Match, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	hits, err := g.attempt(data)
	// Retry only an incomplete match pass, never a detection or a database write.
	if len(hits) == 0 && (errors.Is(err, errIncomplete) || errors.Is(err, ErrTimeout)) {
		return g.attempt(data)
	}
	return hits, err
}

// ErrTimeout distinguishes matcher timeouts from other incomplete scans.
var ErrTimeout = errors.New("secret scan timed out")

var errIncomplete = errors.New("secret scan incomplete after matcher warning")

func (g *guardScanner) attempt(data []byte) ([]Match, error) {
	if g.engine == nil {
		rules, localRules, err := loadRules()
		if err != nil {
			return nil, err
		}
		g.groups = secretGroups(append(rules, localRules...))
		g.warned.Store(false)
		g.timedOut.Store(false)
		warn := func(format string, _ ...any) {
			// Titus reports timeout warnings through a static format string. Never retain arguments.
			if strings.Contains(format, "timeout") {
				g.timedOut.Store(true)
			}
			g.warned.Store(true)
		}
		g.engine, err = matcher.New(matcher.Config{Rules: rules, WarnFunc: warn})
		if err == nil {
			g.local, err = newLocalMatcher(localRules, warn)
			if err != nil {
				_ = g.engine.Close()
				g.engine = nil
			}
		}
		if err != nil {
			return nil, errors.New("secret scanner unavailable")
		}
	}
	raw, err := g.engine.Match(data)
	if err == nil {
		raw, err = withLocalMatches(g.local, raw, data)
	}
	if err != nil || g.warned.Load() {
		_ = g.engine.Close()
		_ = g.local.Close()
		g.local = nil
		g.engine = nil
		if err != nil {
			return nil, errors.New("secret scan failed")
		}
		if hits := safeMatches(raw, data, g.groups); len(hits) > 0 {
			return hits, errIncomplete
		}
		if g.timedOut.Load() {
			return nil, ErrTimeout
		}
		return nil, errIncomplete
	}
	return safeMatches(raw, data, g.groups), nil
}
