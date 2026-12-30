package store

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/blevesearch/bleve/v2"
	"github.com/jmylchreest/aide/aide/pkg/config"
	bolt "go.etcd.io/bbolt"
)

var (
	searchableIndexDirtyKey = []byte("search_rebuild_pending")
	searchRevisionKey       = []byte("search_source_revision")
	legacyMappingKey        = []byte("search_mapping_hash")
)

const projectionBatch = 128

// Only keys and fixed-size fingerprints survive a memory verification
// page. Amortize native range decoding without growing payload batches.
const memoryVerificationBatch = 4096

// Bolt-backed owners hold the writer lock during projection and repair.
// Searches and updates use the surrounding domain's read/write lock.
type domainSearch struct {
	idx                         domainIndex
	db                          *bolt.DB
	domain, backend, searchPath string
	rows, meta                  []byte
	searchDirty                 bool
}

func searchSource(db *bolt.DB, domain string) (*domainSearch, error) {
	s := &domainSearch{db: db, domain: domain}
	switch domain {
	case "memory":
		s.rows, s.meta = BucketMemories, BucketMeta
	case "findings":
		s.rows, s.meta = BucketFindings, BucketFindingsMeta
	case "survey":
		s.rows, s.meta = BucketSurvey, BucketSurveyMeta
	default:
		return nil, fmt.Errorf("unknown domain %q", domain)
	}
	return s, nil
}

func openDomainSearch(db *bolt.DB, domain string) (*domainSearch, error) {
	dir := filepath.Dir(db.Path())
	p, err := readProfile(dir, domain)
	if err != nil {
		return nil, err
	}
	if surveyRecords.native(p) || findingRecords.native(p) {
		return nil, fmt.Errorf("cannot rebuild %s records as a secondary search index", domain)
	}
	s, err := searchSource(db, domain)
	if err != nil {
		return nil, err
	}
	s.backend = "bleve"
	if p.Backend != "" {
		s.backend = p.Backend
	}
	if domain == "memory" && p.Backend == "" && config.Get().Storage.AutoMigrate && hasIndicis {
		// Explicit rollback pins Bleve even when automatic migration remains on.
		if err = s.switchTo(context.Background(), "indicis"); err != nil {
			log.Printf("store: %s automatic migration deferred: %v", domain, err)
			s.backend = "bleve"
		}
	}
	if s.backend == "indicis" && !hasIndicis {
		// Preserve access to user data in compatibility builds. Native readers
		// audit their source on reopen after any writes by these older binaries.
		s.backend = "bleve"
	}
	if s.idx == nil {
		p.Backend = s.backend
		err = s.openSelected(selectedDomainPath(dir, domain, p))
		if err != nil && s.backend == "indicis" {
			// Only derived indexes reach this fallback.
			log.Printf("store: %s Indicis search unavailable, checking Bleve: %v", domain, err)
			s.backend = "bleve"
			err = s.openSelected(domainPath(dir, domain, s.backend))
		}
		if err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *domainSearch) openSelected(path string) error {
	s.searchPath = path
	if err := requireLocalDir(s.searchPath); err != nil {
		return err
	}
	if _, err := os.Stat(s.searchPath); err == nil {
		s.idx, err = s.open(s.searchPath, false)
		if err != nil {
			log.Printf("store: %s search needs repair: %v", s.domain, err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	err := s.check(context.Background())
	if err != nil && s.idx != nil {
		err = errors.Join(err, s.idx.Close())
		s.idx = nil
	}
	return err
}

func (s *domainSearch) open(path string, create bool) (domainIndex, error) {
	if s.backend == "indicis" {
		return openIndicisDomain(path, s.domain)
	}
	var idx bleve.Index
	var err error
	if create {
		m, e := domainMapping(s.domain)
		if e != nil {
			return nil, e
		}
		idx, err = bleve.New(path, m)
	} else {
		idx, err = bleve.Open(path)
	}
	if err != nil {
		return nil, err
	}
	return &bleveDomain{index: idx, domain: s.domain}, nil
}

func (s *domainSearch) mapping() (string, error) {
	if s.backend == "indicis" {
		return "indicis-" + s.domain + "-v1", nil
	}
	m, err := domainMapping(s.domain)
	if err != nil {
		return "", err
	}
	return MappingHash(m), nil
}

func (s *domainSearch) mappingKey() []byte {
	if s.backend == "indicis" {
		return []byte("indicis_search_mapping")
	}
	return legacyMappingKey
}

// Mark the source transaction itself. If the process exits before Apply,
// its next owner cannot mistake an old same-ID hit for a current result.
func markSearchPending(tx *bolt.Tx, bucket []byte) error {
	b := tx.Bucket(bucket)
	prev := b.Get(searchRevisionKey)
	var rev uint64
	if prev != nil {
		if len(prev) != 8 {
			return errors.New("invalid search source revision")
		}
		rev = binary.BigEndian.Uint64(prev)
	}
	if err := b.Put(searchRevisionKey, itob(rev+1)); err != nil {
		return err
	}
	return b.Put(searchableIndexDirtyKey, []byte{1})
}

func (s *domainSearch) stamp() error {
	hash, err := s.mapping()
	if err != nil {
		return err
	}
	err = s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(s.meta)
		if s.backend == "indicis" {
			// Older binaries already understand an absent mapping as a request to
			// rebuild Bleve from Bolt, even for same-ID changes.
			if err := b.Delete(legacyMappingKey); err != nil {
				return err
			}
		}
		if err := b.Put(s.mappingKey(), []byte(hash)); err != nil {
			return err
		}
		if rev := b.Get(searchRevisionKey); rev != nil {
			if err := b.Put([]byte("search_indexed_"+s.backend), bytes.Clone(rev)); err != nil {
				return err
			}
		}
		return b.Delete(searchableIndexDirtyKey)
	})
	if err == nil {
		s.searchDirty = false
	}
	return err
}

type scanMode struct {
	build   bool
	strict  bool
	records bool // Transfer the full JSON. Always fail if any row is unreadable.
}

// Verify the projected bytes, including every key, in bounded pages. Old
// writers can edit a record without advancing AIDE's revision counter.
func (s *domainSearch) scan(ctx context.Context, idx domainIndex, mode scanMode) error {
	var finish func() error
	if bulk, ok := idx.(interface{ beginBulk() (func() error, error) }); ok && mode.build {
		var err error
		finish, err = bulk.beginBulk()
		if err != nil {
			return err
		}
	}
	var count uint64
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(s.rows)
		if b == nil {
			return fmt.Errorf("missing %s source bucket", s.domain)
		}
		size := projectionBatch
		if !mode.build && !mode.records && s.domain == "memory" && s.backend == "indicis" {
			size = memoryVerificationBatch
		}
		docs := make([]domainDocument, 0, size)
		flush := func() error {
			if len(docs) == 0 {
				return nil
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if mode.build {
				return idx.Apply(docs, nil)
			}
			ids := make([]string, len(docs))
			for i, d := range docs {
				ids[i] = d.ID
			}
			got, err := idx.Lookup(ids)
			if err != nil {
				return fmt.Errorf("%w: lookup: %w", errProjectionDrift, err)
			}
			if len(got) != len(docs) {
				return errProjectionDrift
			}
			for i, d := range docs {
				if !bytes.Equal(d.Data, got[i]) {
					return fmt.Errorf("%w: %s %q", errProjectionDrift, s.domain, d.ID)
				}
			}
			return nil
		}
		c := b.Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			doc, err := projectedDocument(s.domain, string(k), v, mode.records)
			if err != nil {
				// A legacy index may already contain unreadable records. Preserve
				// access to the healthy rows, but never migrate an incomplete source.
				if !mode.strict && !mode.records {
					continue
				}
				return fmt.Errorf("decode %s %q: %w", s.domain, k, err)
			}
			if !mode.build {
				doc.Fields = nil
				doc.tags = nil
			}
			docs = append(docs, doc)
			count++
			if len(docs) == cap(docs) {
				if err := flush(); err != nil {
					return err
				}
				docs = docs[:0]
			}
		}
		return flush()
	})
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if mode.build {
		if finish != nil {
			return finish()
		}
		return nil
	}
	indexed, err := idx.Count()
	if err != nil {
		return fmt.Errorf("%w: count: %w", errProjectionDrift, err)
	}
	if indexed != count {
		return fmt.Errorf("%w: %d rows, %d indexed", errProjectionDrift, count, indexed)
	}
	return ctx.Err()
}

func (s *domainSearch) check(ctx context.Context) error {
	return s.verify(ctx, false)
}

func (s *domainSearch) verify(ctx context.Context, migrating bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	hash, err := s.mapping()
	if err != nil {
		return err
	}
	rebuild := s.idx == nil || s.searchDirty
	if err = s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(s.meta)
		rebuild = rebuild || b.Get(searchableIndexDirtyKey) != nil || string(b.Get(s.mappingKey())) != hash ||
			!bytes.Equal(b.Get(searchRevisionKey), b.Get([]byte("search_indexed_"+s.backend)))
		return nil
	}); err != nil {
		return err
	}
	if !rebuild {
		err = s.scan(ctx, s.idx, scanMode{strict: migrating || s.backend == "indicis"})
		if err == nil {
			return nil
		}
		if !errors.Is(err, errProjectionDrift) {
			return err
		}
	}
	return s.rebuild(ctx, migrating)
}

func (s *domainSearch) switchTo(ctx context.Context, backend string) error {
	if backend == "indicis" && !hasIndicis {
		return errors.New("storage migration requires an AIDE build with indicis_backend")
	}
	s.backend = backend
	s.searchPath = domainPath(filepath.Dir(s.db.Path()), s.domain, backend)
	if err := s.rebuild(ctx, true); err != nil {
		return err
	}
	if backend == "indicis" {
		retireLegacySearch(filepath.Dir(s.db.Path()), s.domain)
	}
	return nil
}

// Build in a sibling, close, reopen and verify before retiring anything.
// The profile is the last write. On failure, the previous profile remains
// authoritative and can be opened without reading a partial candidate.
func (s *domainSearch) rebuild(ctx context.Context, activate bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := requireLocalDir(s.searchPath); err != nil {
		return err
	}
	dir := filepath.Dir(s.searchPath)
	staging, err := os.MkdirTemp(dir, ".aide-rebuild-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	path := filepath.Join(staging, "index")
	idx, err := s.open(path, true)
	if err != nil {
		return err
	}
	strict := activate || s.backend == "indicis"
	err = s.scan(ctx, idx, scanMode{build: true, strict: strict})
	if err = errors.Join(err, idx.Close()); err != nil {
		return err
	}
	idx, err = s.open(path, false)
	if err != nil {
		return err
	}
	err = s.scan(ctx, idx, scanMode{strict: strict})
	if err = errors.Join(err, idx.Close()); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(path, derivedMarker), []byte(s.domain+"\n"+filepath.Base(s.searchPath)), 0600); err != nil {
		return err
	}
	if s.idx != nil {
		err = s.idx.Close()
		s.idx = nil
		if err != nil {
			return err
		}
	}
	s.searchDirty = true
	if err = installDerived(path, s.searchPath, func() error {
		var e error
		s.idx, e = s.open(s.searchPath, false)
		if e != nil {
			return e
		}
		if e = ctx.Err(); e == nil {
			e = s.stamp()
		}
		if e == nil && activate {
			e = writeProfile(dir, storageProfile{Version: 1, Domain: s.domain, Backend: s.backend, Schema: 1})
		}
		if e != nil {
			if activate && s.backend == "bleve" {
				e = errors.Join(e, s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(s.meta).Delete(legacyMappingKey) }))
			}
			_ = s.idx.Close()
			s.idx = nil
			s.searchDirty = true
		}
		return e
	}); err != nil {
		return err
	}
	return nil
}

func (s *domainSearch) apply(puts []domainDocument, deletes []string) error {
	s.searchDirty = true
	if s.idx == nil {
		return errors.New("search index is closed")
	}
	// The Indicis SDK already bounds each transaction. One Apply lets
	// the entire change set share a postings publication and refresh.
	if s.backend == "indicis" {
		if err := s.idx.Apply(puts, deletes); err != nil {
			return err
		}
		return s.stamp()
	}
	for len(deletes) > 0 || len(puts) > 0 {
		batch := deletes[:min(len(deletes), projectionBatch)]
		inserts := puts[:min(len(puts), projectionBatch-len(batch))]
		if err := s.idx.Apply(inserts, batch); err != nil {
			return err
		}
		deletes = deletes[len(batch):]
		puts = puts[len(inserts):]
	}
	return s.stamp()
}

func (s *domainSearch) repairSearchLocked() error {
	if !s.searchDirty {
		return nil
	}
	return s.check(context.Background())
}

// Check before bolt.Open, which otherwise initializes a missing or empty
// file. A surviving index can contain the only recoverable copy of a review.
// Never treat that situation as a new, empty project.
func protectSource(path, domain string) (bool, error) {
	dir := filepath.Dir(path)
	if _, err := readProfile(dir, domain); err != nil {
		return false, err
	}
	evidence := false
	paths := []string{domainPath(dir, domain, "bleve"), domainPath(dir, domain, "indicis")}
	if domain == "survey" {
		paths = append(paths, filepath.Join(dir, "search.indicis-v1"))
	}
	for _, name := range paths {
		if _, e := os.Lstat(name); e == nil {
			evidence = true
			break
		} else if !os.IsNotExist(e) {
			return false, e
		}
	}
	if !evidence {
		return false, nil
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return false, fmt.Errorf("missing or empty %s source %s alongside search data, restore the original database before opening", domain, path)
	}
	return true, nil
}
