package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	m := &memory.Memory{Content: "ghp_" + strings.Repeat("aB12cD", 6)}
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
	if err := s.AddMemory(&memory.Memory{Content: "safe", Tags: []string{bad}}); err == nil {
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

func TestRedactBeforePersistenceAndIndex(t *testing.T) {
	s, err := NewCombinedStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const raw = "password=ottercanary42"
	const masked = "password=[REDACTED-SECRET]"
	m := &memory.Memory{Category: memory.CategorySession, Content: "Staging " + raw}
	if err := s.AddMemory(m); err != nil {
		t.Fatal(err)
	}
	if m.Content != "Staging "+masked {
		t.Fatal("returned raw memory")
	}
	got, err := s.GetMemory(m.ID)
	if err != nil || got.Content != m.Content {
		t.Fatal("stored memory differs")
	}
	hits, err := s.SearchMemories("ottercanary42", 10)
	if err != nil || len(hits) != 0 {
		t.Fatal("credential in search")
	}
	m.Content = "Updated " + raw
	if err := s.UpdateMemory(m); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetMemory(m.ID)
	if err != nil || got.Content != "Updated "+masked {
		t.Fatal("unsafe update")
	}
	d := &memory.Decision{Topic: "safe", Decision: "Use " + raw, Rationale: raw, Details: "Details " + raw}
	if err := s.SetDecision(d); err != nil {
		t.Fatal(err)
	}
	history, err := s.GetDecisionHistory("safe")
	if err != nil || len(history) != 1 || history[0].Decision != "Use "+masked || history[0].Details != "Details "+masked || history[0].Rationale != masked {
		t.Fatal("unsafe history")
	}
	events, err := s.ListObserveEvents(ObserveFilter{Kind: observe.KindRedaction})
	if err != nil || len(events) != 3 {
		t.Fatal("expected one redaction per record")
	}
	report, err := s.AuditSecrets(t.Context())
	if err != nil || report.Scanned != 2 || len(report.Issues) != 0 {
		t.Fatal("sanitized records failed audit")
	}
}

func TestSecretCopiesAndAmbiguousBoundaries(t *testing.T) {
	db, err := NewCombinedStore(filepath.Join(t.TempDir(), "records.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const value = "ottercanary42"
	const marker = "[REDACTED-SECRET]"
	m := &memory.Memory{Content: "password=" + value + " (repeat " + value + ")", Category: memory.CategoryLearning}
	if err := db.AddMemory(m); err != nil {
		t.Fatal(err)
	}
	for _, unsafe := range []string{"DB_PASSWORD=blue,tail789", "DB_PASSWORD=blue;tail789", "Use --password=blue\\ tail789"} {
		m.Content = unsafe
		if err := db.UpdateMemory(m); err == nil {
			t.Fatal("accepted ambiguous credential")
		}
	}
	got, err := db.GetMemory(m.ID)
	if err != nil || got.Content != "password="+marker+" (repeat "+marker+")" {
		t.Fatal("unexpected stored memory")
	}
	for _, word := range []string{value, "tail789"} {
		hits, err := db.SearchMemories(word, 10)
		if err != nil || len(hits) > 0 {
			t.Fatal("credential material indexed")
		}
	}
	d := &memory.Decision{Topic: "example", Decision: "Use " + value, Rationale: "Also " + value, Details: "https://example.invalid/?token=" + value + "&mode=readonly"}
	if err := db.SetDecision(d); err != nil {
		t.Fatal(err)
	}
	saved, err := db.GetDecision(d.Topic)
	if err != nil || saved.Decision != "Use "+marker || saved.Rationale != "Also "+marker || saved.Details != "https://example.invalid/?token="+marker+"&mode=readonly" {
		t.Fatal("unexpected stored decision")
	}
	d = &memory.Decision{Topic: "punctuation", Decision: "Use " + value, Details: "password=" + value + "."}
	if err := db.SetDecision(d); err != nil {
		t.Fatal(err)
	}
	saved, err = db.GetDecision(d.Topic)
	if err != nil || saved.Decision != "Use "+marker || strings.Contains(saved.Details, value) {
		t.Fatal("punctuated credential survived")
	}
}

func TestDeleteLegacySecretTopic(t *testing.T) {
	db, err := NewBoltStore(filepath.Join(t.TempDir(), "records.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const topic = "password=ottercanary42"
	if err := db.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(BucketDecisions).Put([]byte(topic+":1"), []byte("{}"))
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := db.DeleteDecision(topic); err != nil || n != 1 {
		t.Fatal("failed local cleanup")
	}
	if all, err := db.ListTombstones(); err != nil || len(all) != 0 {
		t.Fatal("copied unsafe topic into deletion marker")
	}
}

func TestAuditLegacyTombstone(t *testing.T) {
	db, err := NewBoltStore(filepath.Join(t.TempDir(), "records.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	marker := &memory.Tombstone{Kind: memory.TombstoneKindDecisionTopic, ID: "password=ottercanary42", DeletedAt: time.Now()}
	if err := db.AddTombstone(marker); err == nil {
		t.Error("accepted unsafe marker")
	}
	data, err := json.Marshal(marker)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(BucketTombstones).Put(tombstoneKey(marker.Kind, marker.ID), data)
	}); err != nil {
		t.Fatal(err)
	}
	report, err := db.AuditSecrets(t.Context())
	if err != nil || report.Scanned != 1 || len(report.Issues) != 1 || strings.Contains(fmt.Sprint(report), "ottercanary42") {
		t.Fatal("unsafe or incomplete tombstone audit")
	}
}
