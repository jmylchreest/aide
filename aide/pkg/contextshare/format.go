// Package contextshare implements the .aide/shared/ replication surface:
// a deterministic, file-per-record projection of the shareable subset of the
// store (decisions, memories, tombstones), designed to be committed to git.
//
// Layout:
//
//	.aide/shared/
//	  decisions/<sanitized-topic>-<hash8>/<created-at-unixnano>.md  # one file per decision version, write-once
//	  memories/<ulid>.md                                            # one file per shareable memory
//	  tombstones/<ulid-or-topic-name>.md                            # deletions, TTL'd
//	  manifest.json                                                 # format version, content watermark, deletion horizon
//
// The per-record format coexists with the legacy aggregate layout in the same
// directory without name collisions: a legacy decision is a file
// (decisions/<topic>.md), a per-record decision is a directory
// (decisions/<topic>-<hash>/<ts>.md); a legacy memory is a multi-entry
// category file (memories/<category>.md), a per-record memory is a single-entry
// ULID file (memories/<ulid>.md). The first per-record export migrates any
// legacy aggregates into the store and deletes them (see the cmd layer).
//
// Record files are named by their identity (ULID / version timestamp), so
// re-exports of unchanged content are byte-identical and concurrent
// publishers cannot collide on a path. Deletion happens only via tombstone
// files — there is no snapshot-style stale-file cleanup in this layout.
//
// Every byte of the tree, manifest included, is a function of the records it
// holds: exporting an unchanged store rewrites nothing, so a context tree
// under version control only produces a diff when the context actually moved.
package contextshare

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/memory"
)

const (
	// ManifestVersion is the current context tree format version. v1 trees
	// carry an export-time watermark and no horizon; see checkStaleGuard for
	// how they are still consumed.
	ManifestVersion = 2

	// ManifestName is the manifest file name at the context tree root.
	ManifestName = "manifest.json"

	// DefaultTombstoneTTL is how long tombstones are retained and honoured.
	// Dropping one is what advances a tree's deletion horizon, so this is
	// also the longest a consumer may go between imports.
	DefaultTombstoneTTL = 90 * 24 * time.Hour

	decisionsDir  = "decisions"
	memoriesDir   = "memories"
	tombstonesDir = "tombstones"
)

// Manifest is the context tree manifest.
//
// Watermark is the newest record timestamp in the tree — how current the
// content is, not when the export ran. Horizon is the deletion horizon: the
// newest DeletedAt among tombstones this tree has garbage-collected, i.e. the
// point before which its record of deletions is no longer complete. It is
// monotonic and zero on a tree that has never dropped one, which reads as
// "complete since inception".
//
// Both are functions of the records, so re-exporting an unchanged store
// produces an identical manifest.
type Manifest struct {
	Version   int
	Watermark time.Time
	Horizon   time.Time
}

// manifestWire is the on-disk shape. An absent horizon marshals away
// entirely, so a v2 tree that has GC'd nothing differs from a v1 one only in
// its version number.
type manifestWire struct {
	Version   int    `json:"version"`
	Watermark string `json:"watermark"`
	Horizon   string `json:"horizon,omitempty"`
}

func (m Manifest) MarshalJSON() ([]byte, error) {
	w := manifestWire{Version: m.Version, Watermark: m.Watermark.UTC().Format(time.RFC3339Nano)}
	if !m.Horizon.IsZero() {
		w.Horizon = m.Horizon.UTC().Format(time.RFC3339Nano)
	}
	return json.Marshal(w)
}

func (m *Manifest) UnmarshalJSON(data []byte) error {
	var w manifestWire
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	watermark, err := time.Parse(time.RFC3339Nano, w.Watermark)
	if err != nil {
		return fmt.Errorf("malformed watermark %q: %w", w.Watermark, err)
	}
	m.Version, m.Watermark = w.Version, watermark
	if w.Horizon == "" {
		m.Horizon = time.Time{}
		return nil
	}
	if m.Horizon, err = time.Parse(time.RFC3339Nano, w.Horizon); err != nil {
		return fmt.Errorf("malformed horizon %q: %w", w.Horizon, err)
	}
	return nil
}

// WriteManifest writes the manifest, leaving the file untouched when it
// already holds these bytes. Skipping the rewrite keeps mtimes stable for
// anything watching the tree.
func WriteManifest(root string, m Manifest) error {
	if m.Version == 0 {
		m.Version = ManifestVersion
	}
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	path := filepath.Join(root, ManifestName)
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, data) {
		return nil
	}
	return os.WriteFile(path, data, 0o644)
}

// ReadManifest reads and validates the manifest. A missing file surfaces as
// fs.ErrNotExist.
func ReadManifest(root string) (*Manifest, error) {
	data, err := os.ReadFile(filepath.Join(root, ManifestName))
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("malformed manifest: %w", err)
	}
	return &m, nil
}

// sanitizeRe matches everything that is not filename-safe.
var sanitizeRe = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// SanitizeTopic converts a decision topic to a safe, length-capped directory
// or file name. Identity still lives in the record frontmatter, so lossy
// sanitisation here only affects the on-disk grouping.
func SanitizeTopic(s string) string {
	safe := sanitizeRe.ReplaceAllString(s, "-")
	safe = strings.Trim(safe, "-")
	if safe == "" {
		safe = "unnamed"
	}
	if len(safe) > 100 {
		safe = safe[:100]
	}
	return safe
}

// TopicName returns the collision-free directory/file name for a decision
// topic: the sanitized topic plus the first 8 hex chars of sha256(raw topic).
// Sanitisation is lossy ("auth strategy" and "auth-strategy" both sanitise to
// "auth-strategy"), so distinct raw topics would otherwise share a path and
// the write-once guards in export could silently drop records or tombstones.
// Identity still lives in record frontmatter; import never parses paths.
func TopicName(topic string) string {
	sum := sha256.Sum256([]byte(topic))
	return SanitizeTopic(topic) + "-" + hex.EncodeToString(sum[:4])
}

// IsShareableMemory determines if a memory is worth sharing via git.
// Memories with scope:global, project:*, or certain categories are shareable.
// Session-specific memories (session:*) without project scope are excluded.
func IsShareableMemory(m *memory.Memory) bool {
	// Always share gotchas, patterns, and decisions.
	// Other categories (learning, issue, discovery, blocker) require explicit tags.
	switch m.Category {
	case memory.CategoryGotcha, memory.CategoryPattern:
		return true
	case memory.CategoryDecision:
		return true
	case memory.CategoryLearning, memory.CategoryIssue, memory.CategoryDiscovery, memory.CategoryBlocker:
		// Fall through to tag-based checks below
	case memory.CategoryAbandoned:
		// Abandoned memories are not shareable by default
	default:
		// Instinct and any future categories: tag-gated, fall through below.
	}

	// Check tags for sharing signals
	for _, tag := range m.Tags {
		if tag == "scope:global" {
			return true
		}
		if strings.HasPrefix(tag, "project:") {
			return true
		}
	}

	return false
}

// DecisionPath returns the path of a decision version record under root.
// The file name is the decision's CreatedAt UnixNano — its store identity —
// which makes version files write-once and lineage a directory listing.
// The topic directory carries a hash suffix so distinct topics that sanitise
// to the same name can never collide on a version file path.
func DecisionPath(root string, d *memory.Decision) string {
	return filepath.Join(root, decisionsDir, TopicName(d.Topic),
		strconv.FormatInt(d.CreatedAt.UnixNano(), 10)+".md")
}

// MemoryPath returns the path of a memory record under root.
func MemoryPath(root, id string) string {
	return filepath.Join(root, memoriesDir, id+".md")
}

// TombstonePath returns the path of a tombstone record under root. Memory
// tombstones use the plain ULID (already collision-free); decision-topic
// tombstones use the same hash-suffixed name as decision directories so
// distinct topics that sanitise alike get distinct tombstone files.
func TombstonePath(root string, t *memory.Tombstone) string {
	name := t.ID
	if t.Kind == memory.TombstoneKindDecisionTopic {
		name = TopicName(t.ID)
	}
	return filepath.Join(root, tombstonesDir, name+".md")
}

// --- Record serialisation ---

// MarshalDecision renders a decision version as deterministic markdown with
// YAML frontmatter. Timestamps are full-precision RFC3339Nano in UTC so the
// record round-trips its store identity exactly.
func MarshalDecision(d *memory.Decision) []byte {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "topic: %s\n", d.Topic)
	if d.Scope != "" {
		fmt.Fprintf(&b, "scope: %s\n", d.Scope)
	}
	if d.ScopeID != "" {
		id, _ := json.Marshal(d.ScopeID)
		fmt.Fprintf(&b, "scope_id: %s\n", id)
	}
	if len(d.Tags) > 0 {
		tags, _ := json.Marshal(d.Tags)
		fmt.Fprintf(&b, "tags: %s\n", tags)
	}
	if d.Applicability != nil || len(d.Supersedes) > 0 {
		data, _ := json.Marshal(d.DecisionContext)
		fmt.Fprintf(&b, "context: %s\n", data)
	}
	fmt.Fprintf(&b, "decision: %s\n", YAMLEscape(d.Decision))
	if d.Checkout != nil {
		data, _ := json.Marshal(d.Checkout)
		fmt.Fprintf(&b, "checkout: %s\n", data)
	}
	if d.DecidedBy != "" {
		fmt.Fprintf(&b, "decided_by: %s\n", d.DecidedBy)
	}
	if d.Precedence != memory.PrecedenceDefault {
		fmt.Fprintf(&b, "precedence: %d\n", d.Precedence)
	}
	fmt.Fprintf(&b, "created_at: %s\n", d.CreatedAt.UTC().Format(time.RFC3339Nano))
	if len(d.References) > 0 {
		b.WriteString("references:\n")
		for _, ref := range d.References {
			fmt.Fprintf(&b, "  - %s\n", ref)
		}
	}
	b.WriteString("---\n\n")

	fmt.Fprintf(&b, "# %s\n\n", d.Topic)
	fmt.Fprintf(&b, "**Decision:** %s\n", d.Decision)
	if d.Rationale != "" {
		fmt.Fprintf(&b, "\n## Rationale\n\n%s\n", d.Rationale)
	}
	if d.Details != "" {
		fmt.Fprintf(&b, "\n## Details\n\n%s\n", d.Details)
	}
	return []byte(b.String())
}

// ParseDecision parses a decision version record.
func ParseDecision(data []byte) (*memory.Decision, error) {
	front, body, err := splitFrontmatter(data)
	if err != nil {
		return nil, err
	}

	d := &memory.Decision{}
	// listKey tracks which frontmatter list key the current "  - " items
	// belong to, so items under a future list field are not misattributed.
	var listKey string
	for _, line := range front {
		switch {
		case strings.HasPrefix(line, "  - "):
			if listKey == "references" {
				d.References = append(d.References, strings.TrimPrefix(line, "  - "))
			}
			if listKey == "tags" {
				d.Tags = append(d.Tags, YAMLUnescape(strings.TrimSpace(strings.TrimPrefix(line, "  - "))))
			}
		case strings.HasPrefix(line, "references:"):
			listKey = "references"
		case strings.HasPrefix(line, "scope:"):
			listKey = ""
			d.Scope = memory.DecisionScope(YAMLUnescape(strings.TrimSpace(strings.TrimPrefix(line, "scope:"))))
		case strings.HasPrefix(line, "scope_id:"):
			listKey = ""
			raw := strings.TrimSpace(strings.TrimPrefix(line, "scope_id:"))
			if strings.HasPrefix(raw, "\"") {
				if err := json.Unmarshal([]byte(raw), &d.ScopeID); err != nil {
					return nil, fmt.Errorf("invalid decision scope ID: %w", err)
				}
			} else {
				d.ScopeID = raw
			}
		case strings.HasPrefix(line, "tags:"):
			listKey = "tags"
			if inline := strings.TrimSpace(strings.TrimPrefix(line, "tags:")); inline != "" {
				if err := json.Unmarshal([]byte(inline), &d.Tags); err != nil {
					return nil, fmt.Errorf("invalid decision tags: %w", err)
				}
				listKey = ""
			}
		case strings.HasPrefix(line, "topic:"):
			listKey = ""
			d.Topic = strings.TrimSpace(strings.TrimPrefix(line, "topic:"))
		case strings.HasPrefix(line, "decision:"):
			listKey = ""
			d.Decision = YAMLUnescape(strings.TrimSpace(strings.TrimPrefix(line, "decision:")))
		case strings.HasPrefix(line, "context:"):
			listKey = ""
			if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "context:"))), &d.DecisionContext); err != nil {
				return nil, fmt.Errorf("invalid decision context: %w", err)
			}
			if err := d.Validate(d.Topic); err != nil {
				return nil, err
			}
		case strings.HasPrefix(line, "checkout:"):
			if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "checkout:"))), &d.Checkout); err != nil {
				return nil, fmt.Errorf("invalid checkout provenance: %w", err)
			}
		case strings.HasPrefix(line, "decided_by:"):
			listKey = ""
			d.DecidedBy = strings.TrimSpace(strings.TrimPrefix(line, "decided_by:"))
		case strings.HasPrefix(line, "precedence:"):
			listKey = ""
			n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "precedence:")))
			if err != nil {
				return nil, fmt.Errorf("malformed precedence: %w", err)
			}
			d.Precedence = n
		case strings.HasPrefix(line, "created_at:"):
			listKey = ""
			t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(strings.TrimPrefix(line, "created_at:")))
			if err != nil {
				return nil, fmt.Errorf("malformed created_at: %w", err)
			}
			d.CreatedAt = t
		default:
			listKey = ""
		}
	}
	if d.Topic == "" {
		return nil, errors.New("missing topic in frontmatter")
	}
	if d.Decision == "" {
		return nil, errors.New("missing decision in frontmatter")
	}
	if d.CreatedAt.IsZero() {
		return nil, errors.New("missing created_at in frontmatter")
	}

	if err := d.ValidateMetadata(); err != nil {
		return nil, err
	}

	parseDecisionBody(d, body)
	return d, nil
}

func parseDecisionBody(d *memory.Decision, body []byte) {
	// Body: rationale/details live under their section headings.
	var section string
	var rationale, details []string
	for _, line := range strings.Split(string(body), "\n") {
		switch {
		case line == "## Rationale" && section == "":
			section = "rationale"
		case line == "## Details" && section != "details":
			section = "details"
		default:
			switch section {
			case "rationale":
				rationale = append(rationale, line)
			case "details":
				details = append(details, line)
			}
		}
	}
	d.Rationale = strings.TrimSpace(strings.Join(rationale, "\n"))
	d.Details = strings.TrimSpace(strings.Join(details, "\n"))
}

// Leave existing simple tags in block form and quote tags with YAML syntax.
var plainMemoryTag = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./:+-]*[A-Za-z0-9_./+-]$|^[A-Za-z0-9_]$`)

// MarshalMemory renders a memory record. The body is the content verbatim,
// so the record is usable as plain LLM context without aide.
func MarshalMemory(m *memory.Memory) []byte {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "id: %s\n", m.ID)
	fmt.Fprintf(&b, "category: %s\n", m.Category)
	if len(m.Tags) > 0 {
		if slices.ContainsFunc(m.Tags, func(tag string) bool { return !plainMemoryTag.MatchString(tag) }) {
			tags, _ := json.Marshal(m.Tags)
			fmt.Fprintf(&b, "tags: %s\n", tags)
		} else {
			b.WriteString("tags:\n")
			for _, tag := range m.Tags {
				fmt.Fprintf(&b, "  - %s\n", tag)
			}
		}
	}
	if m.Priority != 0 {
		fmt.Fprintf(&b, "priority: %s\n", strconv.FormatFloat(float64(m.Priority), 'g', -1, 32))
	}
	for _, field := range []struct{ key, value string }{{"plan", m.Plan}, {"agent", m.Agent}} {
		if field.value != "" {
			value, _ := json.Marshal(field.value)
			fmt.Fprintf(&b, "%s: %s\n", field.key, value)
		}
	}
	fmt.Fprintf(&b, "created_at: %s\n", m.CreatedAt.UTC().Format(time.RFC3339Nano))
	if !m.UpdatedAt.IsZero() {
		fmt.Fprintf(&b, "updated_at: %s\n", m.UpdatedAt.UTC().Format(time.RFC3339Nano))
	}
	b.WriteString("---\n\n")
	b.WriteString(m.Content)
	b.WriteString("\n")
	return []byte(b.String())
}

// ParseMemory parses a memory record. The body round-trips verbatim: exactly
// one separating newline after the frontmatter and one trailing newline are
// stripped, nothing else is touched.
func ParseMemory(data []byte) (*memory.Memory, error) {
	front, body, err := splitFrontmatter(data)
	if err != nil {
		return nil, err
	}

	m := &memory.Memory{}
	// listKey tracks which frontmatter list key the current "  - " items
	// belong to, so items under a future list field are not misattributed.
	var listKey string
	for _, line := range front {
		switch {
		case strings.HasPrefix(line, "  - "):
			if listKey == "tags" {
				m.Tags = append(m.Tags, strings.TrimPrefix(line, "  - "))
			}
		case strings.HasPrefix(line, "tags:"):
			listKey = "tags"
			if inline := strings.TrimSpace(strings.TrimPrefix(line, "tags:")); inline != "" {
				if err := json.Unmarshal([]byte(inline), &m.Tags); err != nil {
					return nil, fmt.Errorf("invalid memory tags: %w", err)
				}
				listKey = ""
			}
		case strings.HasPrefix(line, "id:"):
			listKey = ""
			m.ID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		case strings.HasPrefix(line, "category:"):
			listKey = ""
			m.Category = memory.Category(strings.TrimSpace(strings.TrimPrefix(line, "category:")))
		case strings.HasPrefix(line, "priority:"):
			listKey = ""
			n, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimPrefix(line, "priority:")), 32)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
				return nil, errors.New("invalid memory priority")
			}
			m.Priority = float32(n)
		case strings.HasPrefix(line, "plan:"), strings.HasPrefix(line, "agent:"):
			listKey = ""
			key, value, _ := strings.Cut(line, ":")
			value = strings.TrimSpace(value)
			if strings.HasPrefix(value, "\"") {
				var decoded string
				if err := json.Unmarshal([]byte(value), &decoded); err != nil {
					return nil, fmt.Errorf("invalid memory %s: %w", key, err)
				}
				value = decoded
			}
			if key == "plan" {
				m.Plan = value
			} else {
				m.Agent = value
			}
		case strings.HasPrefix(line, "created_at:"):
			listKey = ""
			t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(strings.TrimPrefix(line, "created_at:")))
			if err != nil {
				return nil, fmt.Errorf("malformed created_at: %w", err)
			}
			m.CreatedAt = t
		case strings.HasPrefix(line, "updated_at:"):
			listKey = ""
			t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(strings.TrimPrefix(line, "updated_at:")))
			if err != nil {
				return nil, fmt.Errorf("malformed updated_at: %w", err)
			}
			m.UpdatedAt = t
		default:
			listKey = ""
		}
	}
	if m.ID == "" {
		return nil, errors.New("missing id in frontmatter")
	}
	if m.CreatedAt.IsZero() {
		return nil, errors.New("missing created_at in frontmatter")
	}

	content := string(body)
	content = strings.TrimPrefix(content, "\n")
	content = strings.TrimSuffix(content, "\n")
	m.Content = content
	if m.Content == "" {
		return nil, errors.New("empty memory content")
	}
	return m, nil
}

// MarshalTombstone renders a tombstone record (frontmatter only, no body).
func MarshalTombstone(t *memory.Tombstone) []byte {
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "id: %s\n", t.ID)
	fmt.Fprintf(&b, "kind: %s\n", t.Kind)
	fmt.Fprintf(&b, "deleted_at: %s\n", t.DeletedAt.UTC().Format(time.RFC3339Nano))
	b.WriteString("---\n")
	return []byte(b.String())
}

// ParseTombstone parses a tombstone record.
func ParseTombstone(data []byte) (*memory.Tombstone, error) {
	front, _, err := splitFrontmatter(data)
	if err != nil {
		return nil, err
	}

	t := &memory.Tombstone{}
	for _, line := range front {
		switch {
		case strings.HasPrefix(line, "id:"):
			t.ID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		case strings.HasPrefix(line, "kind:"):
			t.Kind = strings.TrimSpace(strings.TrimPrefix(line, "kind:"))
		case strings.HasPrefix(line, "deleted_at:"):
			ts, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(strings.TrimPrefix(line, "deleted_at:")))
			if err != nil {
				return nil, fmt.Errorf("malformed deleted_at: %w", err)
			}
			t.DeletedAt = ts
		}
	}
	if t.ID == "" {
		return nil, errors.New("missing id in frontmatter")
	}
	if t.Kind != memory.TombstoneKindMemory && t.Kind != memory.TombstoneKindDecisionTopic {
		return nil, fmt.Errorf("unknown tombstone kind %q", t.Kind)
	}
	if t.DeletedAt.IsZero() {
		return nil, errors.New("missing deleted_at in frontmatter")
	}
	return t, nil
}

// splitFrontmatter splits a record into frontmatter lines and the raw body
// following the closing delimiter. Only the first two `---` lines are
// significant, so bodies containing `---` lines are untouched.
func splitFrontmatter(data []byte) (front []string, body []byte, err error) {
	s := string(data)
	if !strings.HasPrefix(s, "---\n") {
		return nil, nil, errors.New("missing frontmatter opening delimiter")
	}
	rest := s[4:]
	if idx := strings.Index(rest, "\n---\n"); idx >= 0 {
		return strings.Split(rest[:idx], "\n"), []byte(rest[idx+5:]), nil
	}
	// Frontmatter-only records may end with a bare closing delimiter.
	if strings.HasSuffix(rest, "\n---") {
		return strings.Split(strings.TrimSuffix(rest, "\n---"), "\n"), nil, nil
	}
	return nil, nil, errors.New("missing frontmatter closing delimiter")
}

// YAMLEscape wraps a string in quotes if it contains YAML-special characters.
func YAMLEscape(s string) string {
	if strings.ContainsAny(s, ":#{}[]|>&*!%@`'\"\\,\n") {
		escaped := strings.ReplaceAll(s, `"`, `\"`)
		return `"` + escaped + `"`
	}
	return s
}

// YAMLUnescape removes surrounding quotes from a YAML string value.
func YAMLUnescape(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		s = s[1 : len(s)-1]
		s = strings.ReplaceAll(s, `\"`, `"`)
	}
	return s
}
