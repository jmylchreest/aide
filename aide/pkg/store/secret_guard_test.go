package store

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	bolt "go.etcd.io/bbolt"
)

func TestGuardPersistence(t *testing.T) {
	s, err := NewCombinedStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	bad := "password=" + "blue-otter-42"
	blocked := func(err error) {
		t.Helper()
		if err == nil || strings.Contains(err.Error(), "otter") {
			t.Fatalf("expected safe rejection, got %v", err)
		}
	}
	m := &memory.Memory{Content: bad}
	blocked(s.AddMemory(m))
	m.Content = "safe"
	if err := s.AddMemory(m); err != nil {
		t.Fatal(err)
	}
	m.Tags = []string{bad}
	blocked(s.UpdateMemory(m))
	got, err := s.GetMemory(m.ID)
	if err != nil || len(got.Tags) != 0 {
		t.Fatal("changed stored memory")
	}
	blocked(s.SetDecision(&memory.Decision{Topic: "guard", Decision: "safe", References: []string{bad}}))
	ds, err := s.ListDecisions()
	if err != nil || len(ds) != 0 {
		t.Fatal("stored unsafe revision")
	}
}

func TestSecretAuditHistory(t *testing.T) {
	s, err := NewBoltStore(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = s.db.Update(func(tx *bolt.Tx) error {
		for i := range 60 {
			m := memory.Memory{Content: "ok", Tags: []string{"forget"}}
			if i == 59 {
				m.Content = "password=" + "blue-otter-42"
			}
			data, err := json.Marshal(m)
			if err != nil {
				return err
			}
			if err := tx.Bucket(BucketMemories).Put([]byte(fmt.Sprint(i)), data); err != nil {
				return err
			}
		}
		for i, text := range []string{"password=" + "blue-otter-42", "ok"} {
			data, err := json.Marshal(memory.Decision{Topic: "topic", Details: text})
			if err != nil {
				return err
			}
			if err := tx.Bucket(BucketDecisions).Put([]byte(fmt.Sprintf("topic:%d", i)), data); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	report, err := s.AuditSecrets(t.Context())
	if err != nil || report.Scanned != 62 || len(report.Issues) != 2 || strings.Contains(fmt.Sprint(report), "otter") {
		t.Fatalf("unexpected audit: %+v %v", report, err)
	}
}
