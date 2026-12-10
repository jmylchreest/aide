package personalcontext

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jmylchreest/aide/aide/pkg/memory"
)

const (
	CapabilitiesMethod  = "capabilities"
	ListMethod          = "context.list"
	StatusMethod        = "context.status"
	PromptMethod        = "context.prompt"
	ApplyMethod         = "decision.apply"
	MemoryAddMethod     = "memory.add"
	ListVersion         = 1
	StatusVersion       = 1
	PromptVersion       = 1
	ApplyVersion        = 1
	ApplyStoreVersion   = 2
	MemoryAddVersion    = 1
	MaxDecisionMarkdown = 64 * 1024
	MaxRequest          = 6*MaxDecisionMarkdown + 4096
	MaxResponse         = 256 * 1024
)

// Request describes a Loom operation. The unversioned discovery request is the bootstrap contract. Each operation
// advertises its own versions so changes to writes cannot break older readers.
type Request struct {
	Method      string          `json:"method"`
	Version     int             `json:"version,omitempty"`
	Apply       *ApplyInput     `json:"apply,omitempty"`
	Memory      *MemoryAddInput `json:"memory,omitempty"`
	IfNoneMatch string          `json:"if_none_match,omitempty"`
	Diagnostics bool            `json:"diagnostics,omitempty"`
}

// ApplyInput carries one portable AIDE decision. Import preserves its exact
// revision. Set gives it a new timestamp and can inherit omitted context.
type ApplyInput struct {
	StoreID           string `json:"store_id,omitempty"`
	Markdown          string `json:"markdown"`
	Import            bool   `json:"import,omitempty"`
	InheritContext    bool   `json:"inherit_context,omitempty"`
	InheritPrecedence bool   `json:"inherit_precedence,omitempty"`
	InheritTags       bool   `json:"inherit_tags,omitempty"`
}

type ApplyResponse struct {
	StoreID string `json:"store_id,omitempty"`
	Version int    `json:"version"`
	Status  string `json:"status"`
	Topic   string `json:"topic,omitempty"`
	Error   string `json:"error,omitempty"`
}

// MemoryAddInput creates a new memory in a managed personal store.
type MemoryAddInput struct {
	StoreID  string          `json:"store_id,omitempty"`
	Content  string          `json:"content"`
	Category memory.Category `json:"category,omitempty"`
	Tags     []string        `json:"tags,omitempty"`
}

type MemoryAddResponse struct {
	Version int    `json:"version"`
	Status  string `json:"status"`
	ID      string `json:"id,omitempty"`
	StoreID string `json:"store_id,omitempty"`
	Error   string `json:"error,omitempty"`
}

type PromptResponse struct {
	Version     int      `json:"version"`
	Markdown    string   `json:"markdown"`
	Diagnostics []string `json:"diagnostics,omitempty"`
}

type Capabilities struct {
	Methods  map[string][]int `json:"methods"`
	Features []string         `json:"features,omitempty"`
}

type ListResponse struct {
	Version     int               `json:"version"`
	NotModified bool              `json:"not_modified,omitempty"`
	Hash        string            `json:"hash,omitempty"`
	Records     []json.RawMessage `json:"records"`
	Diagnostics []string          `json:"diagnostics,omitempty"`
	Sources     []Source          `json:"sources"`
}

type Source struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Hash   string `json:"hash,omitempty"`
}

type Record struct {
	StoreID        string                     `json:"store_id,omitempty"`
	Memory         *memory.Memory             `json:"memory,omitempty"`
	Kind           string                     `json:"kind"`
	Hash           string                     `json:"hash,omitempty"`
	SourceID       string                     `json:"source_id"`
	SourceScope    memory.DecisionScope       `json:"source_scope,omitempty"`
	SourceScopeID  string                     `json:"source_scope_id,omitempty"`
	SourcePath     string                     `json:"source_path,omitempty"`
	SourceFileID   string                     `json:"source_file_id,omitempty"`
	WeightModifier int                        `json:"weight_modifier,omitempty"`
	Content        string                     `json:"content"`
	Topic          string                     `json:"topic,omitempty"`
	Rationale      string                     `json:"rationale,omitempty"`
	Details        string                     `json:"details,omitempty"`
	CreatedAt      string                     `json:"created_at,omitempty"`
	DecidedBy      string                     `json:"decided_by,omitempty"`
	Precedence     *int                       `json:"precedence,omitempty"`
	References     []string                   `json:"references,omitempty"`
	Checkout       *memory.CheckoutProvenance `json:"checkout,omitempty"`
	memory.DecisionMetadata
	memory.DecisionContext
}

func (r Record) Validate() error {
	if !validLabel(r.SourceID) || strings.TrimSpace(r.Content) == "" {
		return fmt.Errorf("record requires a source and content")
	}
	if err := r.ValidateMetadata(); err != nil {
		return err
	}
	if err := r.DecisionContext.Validate(r.Topic); err != nil {
		return err
	}
	switch r.Kind {
	case "decision":
		if !validLabel(r.Topic) {
			return fmt.Errorf("decision requires a topic")
		}
		return nil
	case "memory":
		if r.Memory == nil || r.Memory.ID == "" {
			return fmt.Errorf("memory requires an ID")
		}
		return nil
	case "guidance", "reference":
		return nil
	default:
		return fmt.Errorf("unsupported record kind")
	}
}

func validLabel(s string) bool {
	return s != "" && len(s) <= 128 && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\r\n\t")
}

// Status reports the snapshot identity and each source identity without
// returning any of the source text.
type Status struct {
	Version     int      `json:"version"`
	Hash        string   `json:"hash"`
	Diagnostics []string `json:"diagnostics,omitempty"`
	Sources     []Source `json:"sources"`
}

// SourceFileID identifies a canonical local path without exposing it in the snapshot.
func SourceFileID(realpath string) string {
	return HashJSON(filepath.ToSlash(filepath.Clean(realpath)))
}

// HashJSON hashes the deterministic JSON encoding of typed wire values.
// Input ordering for collections is set by the caller.
func HashJSON(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic(err) // The caller supplies only serializable wire structs.
	}
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (r *ListResponse) SetHashes() {
	bySource := make(map[string][]string)
	for index, raw := range r.Records {
		var record Record
		if err := json.Unmarshal(raw, &record); err != nil {
			panic(err) // Companion records were encoded from this type.
		}
		record.Hash = ""
		record.Hash = HashJSON(record)
		bySource[record.SourceID] = append(bySource[record.SourceID], record.Hash)
		data, err := json.Marshal(record)
		if err != nil {
			panic(err)
		}
		r.Records[index] = data
	}
	hashes := make([]string, 0, len(r.Sources))
	for i, source := range r.Sources {
		records := bySource[source.ID]
		r.Sources[i].Hash = HashJSON(struct {
			ID      string   `json:"id"`
			Status  string   `json:"status"`
			Records []string `json:"records"`
		}{source.ID, source.Status, records})
		hashes = append(hashes, r.Sources[i].Hash)
	}
	r.Hash = HashJSON(hashes)
}
