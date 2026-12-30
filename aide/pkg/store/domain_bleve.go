package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/document"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/blevesearch/bleve/v2/search/query"
	index "github.com/blevesearch/bleve_index_api"
)

type bleveDomain struct {
	index  bleve.Index
	domain string
}

func domainMapping(domain string) (mapping.IndexMapping, error) {
	switch domain {
	case "memory":
		return buildIndexMapping()
	case "code":
		return buildCodeIndexMapping()
	case "findings":
		return buildFindingsIndexMapping()
	case "survey":
		return buildSurveyIndexMapping()
	}
	return nil, fmt.Errorf("unknown search domain %q", domain)
}

func (b *bleveDomain) Count() (uint64, error) { return b.index.DocCount() }
func (b *bleveDomain) Close() error           { return b.index.Close() }

// Scorch rewrites all internal values on each snapshot. Keep fingerprints
// in stored-only fields so new batches only write the changed documents.
const digestField = "_aide_source"

// Older indexes keep one internal value per document. Retire it on write.
func digestKey(id string) []byte { return []byte("aide.source/" + id) }

func (b *bleveDomain) Apply(puts []domainDocument, deletes []string) error {
	batch := b.index.NewBatch()
	for _, id := range deletes {
		batch.Delete(id)
		batch.DeleteInternal(digestKey(id))
	}
	for _, d := range puts {
		fields := make(map[string]any, len(d.Fields)+3)
		for k, v := range d.Fields {
			fields[k] = v
		}
		if b.domain == "memory" {
			fields["id"] = d.ID
			fields["content_edge"] = d.Fields["content"]
			fields["content_ngram"] = d.Fields["content"]
			fields["tags"] = d.tags
		} else if b.domain == "findings" {
			fields["accepted"] = d.Fields["accepted"] == "true"
		}
		doc := document.NewDocument(d.ID)
		if err := b.index.Mapping().MapDocument(doc, fields); err != nil {
			return err
		}
		doc.AddField(document.NewTextFieldWithIndexingOptions(digestField, nil, d.Data, index.StoreField))
		if err := batch.IndexAdvanced(doc); err != nil {
			return err
		}
		batch.DeleteInternal(digestKey(d.ID))
	}
	if batch.Size() == 0 {
		return nil
	}
	return b.index.Batch(batch)
}

func (b *bleveDomain) Lookup(ids []string) ([][]byte, error) {
	out := make([][]byte, len(ids))
	for i, id := range ids {
		doc, err := b.index.Document(id)
		if err != nil {
			return nil, err
		}
		if doc == nil {
			continue
		}
		doc.VisitFields(func(f index.Field) {
			if f.Name() == digestField {
				out[i] = bytes.Clone(f.Value())
			}
		})
		if out[i] == nil {
			out[i], err = b.index.GetInternal(digestKey(id))
			if err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func (b *bleveDomain) Search(q domainQuery) ([]domainHit, error) {
	if b.domain == "memory" {
		hits, err := (&SearchStore{index: b.index}).searchPage(q.Text, q.Limit, q.Offset, q.Filters["category"])
		if err != nil {
			return nil, err
		}
		out := make([]domainHit, len(hits))
		for i, h := range hits {
			out[i] = domainHit{ID: h.ID, Score: h.Score}
		}
		return out, nil
	}
	var queries []query.Query
	if q.Text != "" {
		queries = append(queries, bleve.NewQueryStringQuery(q.Text))
	}
	for field, value := range q.Filters {
		if field == fileContains {
			path := bleve.NewRegexpQuery("(?s).*" + regexp.QuoteMeta(value) + ".*")
			path.SetField("file")
			queries = append(queries, path)
			continue
		}
		term := bleve.NewTermQuery(value)
		term.SetField(field)
		queries = append(queries, term)
	}
	var expr query.Query
	switch len(queries) {
	case 0:
		expr = bleve.NewMatchAllQuery()
	case 1:
		expr = queries[0]
	default:
		expr = bleve.NewConjunctionQuery(queries...)
	}
	req := bleve.NewSearchRequestOptions(expr, q.Limit, q.Offset, false)
	result, err := b.index.Search(req)
	if err != nil {
		return nil, err
	}
	out := make([]domainHit, len(result.Hits))
	for i, h := range result.Hits {
		out[i] = domainHit{ID: h.ID, Score: h.Score}
	}
	return out, nil
}

// Legacy indexes have no AIDE marker. Verify their Bleve mapping and
// reject unknown files, links and busy indexes before removing any data.
func retireBleve(path, domain string) error {
	base := filepath.Base(path)
	if base != "search.bleve" && !(domain == "findings" && base == "findings.idx") {
		return fmt.Errorf("unexpected Bleve path %s", path)
	}
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if !knownSearchLayout(path, false) {
		return fmt.Errorf("unrecognized files in %s", path)
	}
	marker, err := os.ReadFile(filepath.Join(path, derivedMarker))
	if err == nil && string(marker) != domain+"\n"+base {
		return fmt.Errorf("foreign search marker in %s", path)
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var meta struct {
		Storage   string
		IndexType string `json:"index_type"`
	}
	raw, err := os.ReadFile(filepath.Join(path, "index_meta.json"))
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &meta) != nil || meta.IndexType != "scorch" || meta.Storage != "boltdb" {
		return fmt.Errorf("unrecognized Bleve format at %s", path)
	}
	if info, e := os.Lstat(filepath.Join(path, "store", "root.bolt")); e != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("missing Bleve data at %s", path)
	}
	want, err := domainMapping(domain)
	if err != nil {
		return err
	}
	idx, err := bleve.OpenUsing(path, map[string]any{"read_only": true, "bolt_timeout": "250ms"})
	if err != nil {
		return err
	}
	hash := MappingHash(idx.Mapping())
	if err = idx.Close(); err != nil {
		return err
	}
	if hash == "" || hash != MappingHash(want) {
		return fmt.Errorf("unexpected %s mapping at %s", domain, path)
	}
	if !knownSearchLayout(path, false) {
		return fmt.Errorf("search layout changed at %s", path)
	}
	return os.RemoveAll(path)
}

// Once the new profile is visible, cleanup errors may leave an inactive
// index behind. Never revert the selection or report the migration as lost.
func retireLegacySearch(dir, domain string) {
	if err := syncStorageDir(dir); err != nil {
		log.Printf("store: keeping %s search after profile sync error: %v", domain, err)
		return
	}
	path := domainPath(dir, domain, "bleve")
	if err := retireBleve(path, domain); err != nil {
		log.Printf("store: keeping old %s search %s: %v", domain, path, err)
	}
	if domain == "survey" {
		legacy := filepath.Join(dir, "search.indicis-v1")
		if requireLocalDir(legacy) == nil && managedDerived(legacy) {
			marker, err := os.ReadFile(filepath.Join(legacy, derivedMarker))
			if err == nil && string(marker) == "survey\nsearch.indicis-v1" {
				if err = os.RemoveAll(legacy); err != nil {
					log.Printf("store: keeping old survey index %s: %v", legacy, err)
				}
			}
		}
	}
}
