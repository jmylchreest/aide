package instinct

import (
	"crypto/sha1"
	"encoding/hex"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/observe"
)

const (
	DefaultMaxPerSession   = 3
	DefaultExpiryDays      = 30
	DefaultRejectionTTLDay = 90
)

// Runner orchestrates a set of parsers over one session's worth of events.
type Runner struct {
	parsers []Parser
}

func NewRunner(parsers ...Parser) *Runner {
	return &Runner{parsers: parsers}
}

// RunOpts bundles per-invocation options for Runner.Run.
type RunOpts struct {
	Mode            RunMode
	Classifications map[string]Classification
}

// Run returns fresh candidates and new evidence for open keyed proposals.
// Reviewed subjects suppress repeat proposals. Without a detector key, legacy
// proposals match by shape and exact content. Deterministic mode skips parsers
// that require an LLM classification.
func (r *Runner) Run(sessionID string, events, crossSession []*observe.Event, existing []Proposal, opts RunOpts) []Proposal {
	ctx := ParserContext{
		Now:              time.Now(),
		SessionID:        sessionID,
		CrossSessionPast: crossSession,
		Classifications:  opts.Classifications,
	}
	seen := make(map[string]Proposal, len(existing))
	for _, e := range existing {
		key := e.identity()
		if _, found := seen[key]; !found {
			seen[key] = e
		} // Existing records arrive newest first.
	}

	out := make([]Proposal, 0)
	perShape := make(map[string]int)
	for _, p := range r.parsers {
		if opts.Mode == RunDeterministic && p.Capabilities().RequiresLLM {
			continue
		}
		cfg := p.DefaultConfig()
		candidates := p.Detect(events, cfg, ctx)
		for _, c := range candidates {
			if c.SessionID == "" {
				c.SessionID = sessionID
			}
			h := c.identity()
			if prior, found := seen[h]; found {
				if prior.Status != StatusOpen || c.SubjectKey() == "" || !prior.hasNewEvidence(c) {
					continue
				}
			}
			if perShape[c.Shape] >= DefaultMaxPerSession {
				continue
			}
			seen[h] = c
			perShape[c.Shape]++

			if c.ProposedAt.IsZero() {
				c.ProposedAt = ctx.Now
			}
			if c.Status == "" {
				c.Status = StatusOpen
			}
			if c.ExpiresAt.IsZero() {
				c.ExpiresAt = ctx.Now.AddDate(0, 0, DefaultExpiryDays)
			}
			out = append(out, c)
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Shape < out[j].Shape
	})
	return out
}

func hashProposal(shape, content string) string {
	h := sha1.Sum([]byte(shape + "\x00" + content))
	return hex.EncodeToString(h[:])
}

// SubjectKey identifies the detector's subject independently of its generated
// wording. Project tags disambiguate proposals in a shared project store.
func (p Proposal) SubjectKey() string {
	var project, key string
	for _, tag := range p.ProposedInstinct.Tags {
		if value, ok := strings.CutPrefix(tag, "instinct_key:"); ok {
			key = value
		}
		if value, ok := strings.CutPrefix(tag, "project:"); ok {
			project = value
		}
	}
	if key == "" {
		return ""
	}
	return p.Shape + "\x00" + project + "\x00" + key
}

func (p Proposal) identity() string {
	if key := p.SubjectKey(); key != "" {
		return key
	}
	return hashProposal(p.Shape, p.ProposedInstinct.Content)
}

func (p Proposal) hasNewEvidence(candidate Proposal) bool {
	if candidate.SessionID != p.SessionID && !slices.Contains(p.Evidence.CrossSessionIDs, candidate.SessionID) {
		return true
	}
	for _, id := range candidate.Evidence.ObserveEventIDs {
		if !slices.Contains(p.Evidence.ObserveEventIDs, id) {
			return true
		}
	}
	return false
}

// Reinforce keeps the original proposal ID, review state and originating
// session. Snapshot examples stay bounded while the event IDs retain provenance.
func (p *Proposal) Reinforce(candidate Proposal) {
	seen := make(map[string]bool, len(p.Evidence.ObserveEventIDs))
	for _, id := range p.Evidence.ObserveEventIDs {
		seen[id] = true
	}
	for _, id := range candidate.Evidence.ObserveEventIDs {
		if !seen[id] {
			seen[id] = true
			p.Evidence.ObserveEventIDs = append(p.Evidence.ObserveEventIDs, id)
		}
	}
	for _, session := range append(slices.Clone(candidate.Evidence.CrossSessionIDs), candidate.SessionID) {
		if session != "" && session != p.SessionID && !slices.Contains(p.Evidence.CrossSessionIDs, session) {
			p.Evidence.CrossSessionIDs = append(p.Evidence.CrossSessionIDs, session)
		}
	}
	for _, e := range candidate.Evidence.Snapshot {
		if len(p.Evidence.Snapshot) >= 5 {
			break
		}
		if e != nil && !slices.ContainsFunc(p.Evidence.Snapshot, func(prior *observe.Event) bool { return prior != nil && prior.ID == e.ID }) {
			p.Evidence.Snapshot = append(p.Evidence.Snapshot, e)
		}
	}
}
