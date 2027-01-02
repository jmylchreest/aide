package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/checkout"
	"github.com/jmylchreest/aide/aide/pkg/findings"
	bolt "go.etcd.io/bbolt"
)

func visitArchivedFindings(s *BoltStore, visit func(ArchivedFinding) error) error {
	return s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketFindingArchive)
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, v []byte) error {
			var row ArchivedFinding
			if err := json.Unmarshal(v, &row); err != nil {
				return err
			}
			return visit(row)
		})
	})
}

func TestRetireFindings(t *testing.T) {
	root := t.TempDir()
	dbPath := filepath.Join(root, "memory.db")
	st, err := NewBoltStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	c := checkout.Info{ID: "one", Root: filepath.Join(root, "gone"), GitDir: filepath.Join(root, "gone.git")}
	dir := filepath.Join(root, "retired")
	fs, err := NewFindingsStore(filepath.Join(dir, "findings"))
	if err != nil {
		t.Fatal(err)
	}
	open := &findings.Finding{ID: "open", Analyzer: findings.AnalyzerReview, Title: "retain me"}
	accepted := &findings.Finding{ID: "accepted", Analyzer: "security", Title: "accepted", Accepted: true}
	for _, f := range []*findings.Finding{open, accepted} {
		if err := fs.AddFinding(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := fs.Close(); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if ok, err := pruneCheckout(dir, c, st, now, nil); err != nil || ok {
		t.Fatalf("mark %t %v", ok, err)
	}
	path := filepath.Join(dir, "findings", "findings.db")
	if err := archiveFindingsFile(path, st, c); err != nil {
		t.Fatal(err)
	}
	if ok, err := pruneCheckout(dir, c, st, now.Add(CheckoutGracePeriod+time.Hour), nil); err != nil || !ok {
		t.Fatalf("prune %t %v", ok, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("checkout not retired")
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = NewBoltStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	seen := map[string]int{}
	err = visitArchivedFindings(st, func(row ArchivedFinding) error {
		var f findings.Finding
		if err := json.Unmarshal(row.Finding, &f); err != nil {
			return err
		}
		if row.Checkout != c || f.Accepted != (f.ID == "accepted") || f.Title == "" {
			t.Fatalf("bad archive %+v %+v", row, f)
		}
		seen[f.ID]++
		return nil
	})
	if err != nil || seen["open"] != 1 || seen["accepted"] != 1 {
		t.Fatalf("archive %v %v", seen, err)
	}
	accepted.Accepted = false
	fs = &FindingsStoreImpl{checkout: c, dispositions: st}
	if err := fs.applyDispositions([]*findings.Finding{open, accepted}); err != nil || open.Accepted || !accepted.Accepted {
		t.Fatalf("dispositions %v %v %v", open, accepted, err)
	}
}

func TestArchiveFailureKeepsCheckout(t *testing.T) {
	root := t.TempDir()
	st, err := NewBoltStore(filepath.Join(root, "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	dir := filepath.Join(root, "stale")
	c := checkout.Info{ID: "one", Root: filepath.Join(root, "gone"), GitDir: filepath.Join(root, "gone.git")}
	path := filepath.Join(dir, "findings", "findings.db")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := bolt.Open(path, 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucket(BucketFindings)
		if err != nil {
			return err
		}
		if err := b.Put([]byte("a"), []byte(`{"id":"a","accepted":true}`)); err != nil {
			return err
		}
		return b.Put([]byte("b"), []byte("null"))
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := pruneCheckout(dir, c, st, now, nil); err != nil {
		t.Fatal(err)
	}
	if ok, err := pruneCheckout(dir, c, st, now.Add(CheckoutGracePeriod+time.Hour), nil); ok || err == nil {
		t.Fatal("expected archive error")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if err := visitArchivedFindings(st, func(ArchivedFinding) error { t.Fatal("partial archive"); return nil }); err != nil {
		t.Fatal(err)
	}
}
