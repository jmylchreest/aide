package store

import (
	"fmt"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/blevesearch/bleve/v2/search/query"
)

type bleveDomain struct {
	index  bleve.Index
	domain string
}

func domainMapping(domain string) (mapping.IndexMapping, error) {
	switch domain {
	case "memory":
		return buildIndexMapping()
	case "findings":
		return buildFindingsIndexMapping()
	case "survey":
		return buildSurveyIndexMapping()
	}
	return nil, fmt.Errorf("unknown search domain %q", domain)
}

func (b *bleveDomain) Count() (uint64, error) { return b.index.DocCount() }
func (b *bleveDomain) Close() error           { return b.index.Close() }

// Keep the source fingerprint outside indexed fields. Bleve publishes
// internal values and document mutations in the same batch.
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
		if err := batch.Index(d.ID, fields); err != nil {
			return err
		}
		batch.SetInternal(digestKey(d.ID), d.Data)
	}
	if batch.Size() == 0 {
		return nil
	}
	return b.index.Batch(batch)
}
func (b *bleveDomain) Lookup(ids []string) ([][]byte, error) {
	out := make([][]byte, len(ids))
	for i, id := range ids {
		digest, err := b.index.GetInternal(digestKey(id))
		if err != nil {
			return nil, err
		}
		if digest == nil {
			continue
		}
		doc, err := b.index.Document(id)
		if err != nil {
			return nil, err
		}
		if doc != nil {
			out[i] = digest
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
