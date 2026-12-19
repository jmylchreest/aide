// Package secrets detects credentials without returning matched text or surrounding context.
package secrets

import (
	"context"
	"embed"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/praetorian-inc/titus"
	"github.com/praetorian-inc/titus/pkg/matcher"
	"github.com/praetorian-inc/titus/pkg/rule"
)

type Match struct {
	start, end                   int
	RuleID, RuleName, Validation string
	Line, Column                 int
	Valid                        bool
}

type Scanner struct{ engine *titus.Scanner }

// New creates a scanner for findings. Only explicit file scans may enable validation.
func New(validate bool) (*Scanner, error) {
	rules, err := loadRules()
	if err != nil {
		return nil, err
	}
	// WithRules replaces the complete set, so always retain provider rules.
	options := []titus.Option{titus.WithRules(rules)}
	if validate {
		options = append(options, titus.WithValidation())
	}
	s, err := titus.NewScanner(options...)
	if err != nil {
		return nil, errors.New("secret scanner unavailable")
	}
	return &Scanner{engine: s}, nil
}
func (s *Scanner) Close() error   { return s.engine.Close() }
func (s *Scanner) RuleCount() int { return s.engine.RuleCount() }

//go:embed rules/*.yml
var custom embed.FS

var reference = regexp.MustCompile(`(?i)^(?:\$[a-z_][a-z0-9_]*|\$\{[a-z_][a-z0-9_]*\}|process\.env\.[a-z_][a-z0-9_]*|<[^>]+>|\[redacted\]|\*+|(?:op|vault|secret)://.+)$`)

func (s *Scanner) Scan(ctx context.Context, data []byte) ([]Match, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, err := s.engine.ScanBytesWithContext(ctx, data)
	if err != nil {
		return nil, errors.New("secret scan failed")
	}
	return distinctMatches(safeMatches(raw, data)), ctx.Err()
}

func safeMatches(raw []*titus.Match, data []byte) []Match {
	var hits []Match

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
		start, end := credentialSpan(m, data)
		if start >= 0 && start == end {
			continue // Empty query parameter.
		}
		if start >= 0 && len(m.Groups) == 1 && (placeholder(string(data[start:end])) || strings.HasPrefix(m.RuleID, "aide.") && reference.Match(data[start:end])) {
			continue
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
		hit.start, hit.end = start, end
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

func loadRules() ([]*titus.Rule, error) {
	builtins, err := titus.LoadBuiltinRules()
	if err != nil {
		return nil, errors.New("cannot load built-in secret rules")
	}
	extra, err := rule.NewLoaderWithFS(custom).LoadBuiltinRules()
	if err != nil || len(extra) == 0 {
		return nil, errors.New("cannot load AIDE secret rules")
	}
	return append(builtins, extra...), nil
}

// The high-level Titus scanner silently skips timed-out rules. For persistence
// use its local matcher directly, fail on warnings and discard any retry queue
// and disabled rules before the next request.
type guardScanner struct {
	mu       sync.Mutex
	engine   matcher.Matcher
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
		rules, err := loadRules()
		if err != nil {
			return nil, err
		}
		g.warned.Store(false)
		g.timedOut.Store(false)
		g.engine, err = matcher.New(matcher.Config{Rules: rules, WarnFunc: func(format string, _ ...any) {
			// Titus reports timeout warnings through a static format string. Never retain arguments.
			if strings.Contains(format, "timeout") {
				g.timedOut.Store(true)
			}
			g.warned.Store(true)
		}})
		if err != nil {
			return nil, errors.New("secret scanner unavailable")
		}
	}
	raw, err := g.engine.Match(data)
	if err != nil || g.warned.Load() {
		_ = g.engine.Close()
		g.engine = nil
		if err != nil {
			return nil, errors.New("secret scan failed")
		}
		if hits := safeMatches(raw, data); len(hits) > 0 {
			return hits, errIncomplete
		}
		if g.timedOut.Load() {
			return nil, ErrTimeout
		}
		return nil, errIncomplete
	}
	return safeMatches(raw, data), nil
}
