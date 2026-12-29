package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

// The domain owns filtering and hydration. An adapter commits deletes before
// puts and must return one entry per requested key, including absent rows.
type domainIndex interface {
	Apply(puts []domainDocument, deletes []string) error
	Search(domainQuery) ([]domainHit, error)
	Count() (uint64, error)
	Lookup(ids []string) ([][]byte, error)
	Close() error
}

// A primary index holds the original JSON. Analyzer replacements publish all
// affected rows in a single generation, including the deletes.
type primaryIndex interface {
	domainIndex
	SortedIDs(context.Context) ([]string, error)
	FilteredIDs(context.Context, map[string]string) ([]string, error)
	FileIDs(context.Context, string, []string) ([]string, error)
	CommitRows(puts []domainDocument, deletes []string) error
}

type domainDocument struct {
	ID     string
	Fields map[string]string
	Data   []byte
	// Bleve's memory mapping indexes each tag separately.
	tags []string
}

type domainQuery struct {
	Text          string
	Filters       map[string]string
	Limit, Offset int
}

type domainHit struct {
	ID    string
	Score float64
}

var errProjectionDrift = errors.New("search index does not match source records")

// Include only searchable fields in the digest. Updating a memory's access
// counters must not invalidate the search index.
func projectedDocument(domain, id string, raw []byte, primary bool) (domainDocument, error) {
	d := domainDocument{ID: id, Fields: make(map[string]string)}
	var storedID string
	var fields map[string]any
	switch domain {
	case "memory":
		var m memory.Memory
		if err := json.Unmarshal(raw, &m); err != nil {
			return d, err
		}
		storedID = m.ID
		d.tags = m.Tags
		fields = map[string]any{"content": m.Content, "category": string(m.Category), "tags": strings.Join(m.Tags, " "), "plan": m.Plan, "agent": m.Agent}
	case "survey":
		var e survey.Entry
		if err := json.Unmarshal(raw, &e); err != nil {
			return d, err
		}
		storedID = e.ID
		fields = surveyEntryToSearchDoc(&e)
	case "findings":
		var f findings.Finding
		if err := json.Unmarshal(raw, &f); err != nil {
			return d, err
		}
		storedID = f.ID
		fields = findingToSearchDoc(&f)
	default:
		return d, fmt.Errorf("unknown search domain %q", domain)
	}
	if id == "" || id != storedID {
		return d, fmt.Errorf("%s record ID does not match its key %q", domain, id)
	}
	for k, v := range fields {
		d.Fields[k] = fmt.Sprint(v)
	}
	if primary {
		// Preserve even fields unknown to this binary in the primary record.
		d.Data = append([]byte(nil), raw...)
	} else {
		data, err := json.Marshal([]any{d.Fields, d.tags})
		if err != nil {
			return d, err
		}
		digest := sha256.Sum256(data)
		d.Data = digest[:]
	}
	return d, nil
}
