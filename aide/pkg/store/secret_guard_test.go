package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/observe"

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

func TestRejectionsAreCountedAndLoggedWithoutInput(t *testing.T) {
	t.Setenv("AIDE_DEBUG", "")
	dir := filepath.Join(t.TempDir(), ".aide")
	if err := os.MkdirAll(filepath.Join(dir, "memory"), 0700); err != nil {
		t.Fatal(err)
	}
	s, err := NewBoltStore(filepath.Join(dir, "memory", "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	bad := "password=" + "blue-otter-42"
	if err := s.AddMemory(&memory.Memory{Content: bad}); err == nil {
		t.Fatal("accepted unsafe memory")
	}
	logPath := filepath.Join(dir, "_logs", "debug.log")
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatal("debug logging enabled by default")
	}
	if err := os.WriteFile(filepath.Join(dir, ".debug"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDecision(&memory.Decision{Topic: bad, Decision: "safe"}); err == nil {
		t.Fatal("accepted unsafe topic")
	}
	if _, err := s.AuditSecrets(t.Context()); err != nil {
		t.Fatal(err)
	}
	events, err := s.ListObserveEvents(ObserveFilter{Kind: observe.KindRejection})
	if err != nil || len(events) != 2 {
		t.Fatalf("expected two rejections: %d, %v", len(events), err)
	}
	for _, e := range events {
		data, err := json.Marshal(e)
		if err != nil || strings.Contains(string(data), "otter") || e.Category != "secret_detected" {
			t.Fatal("invalid rejection event")
		}
	}
	if err := s.AddObserveEvent(&observe.Event{Kind: observe.KindRejection, Name: bad, Category: "secret_detected"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil || strings.Contains(string(data), "otter") || strings.Count(string(data), "\n") != 1 || !strings.Contains(string(data), "operation=decision_set reason=secret_detected") {
		t.Fatal("missing or unsafe debug entry")
	}
}
