package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi/adapter"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/store"
	bolt "go.etcd.io/bbolt"
)

func sessionSelectionFixture(t testing.TB) (*store.BoltStore, string) {
	t.Helper()
	original := config.Get()
	cfg := *original
	cfg.Memory.ScoringEnabled = true
	cfg.Context.InjectionTokenBudget = 512
	config.Set(&cfg)
	t.Cleanup(func() { config.Set(original) })
	db := computeDBPath(t.TempDir())
	if err := os.MkdirAll(filepath.Dir(db), 0700); err != nil {
		t.Fatal(err)
	}
	// Group fixture writes in one transaction to avoid 1,600 fsyncs per test.
	raw, err := bolt.Open(db, 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = raw.Update(func(tx *bolt.Tx) error {
		bucket, err := tx.CreateBucket(store.BucketMemories)
		if err != nil {
			return err
		}
		now := time.Now()
		for i := 0; i < 1600; i++ {
			tag := "project:elsewhere"
			if i == 0 || i >= 1200 {
				tag = "project:test"
			}
			m := &memory.Memory{ID: fmt.Sprintf("%06d", i), Category: "learning", Tags: []string{tag}, Content: "ordinary memory", CreatedAt: now}
			switch i {
			case 0, 1598:
				m.Priority = 10
				m.Tags = append(m.Tags, "verified:true", "source:user")
			case 1597:
				m.Tags = append(m.Tags, "session:older", "session-summary")
				m.Content = strings.Repeat("large optional history ", 600)
				m.CreatedAt = now.Add(-time.Hour)
			case 1599:
				m.Tags = append(m.Tags, "session:newest", "session-summary")
				m.Content = "summary for newest session"
			}
			data, err := json.Marshal(m)
			if err != nil {
				return err
			}
			if err = bucket.Put([]byte(m.ID), data); err != nil {
				return err
			}
		}
		return nil
	})
	closeErr := raw.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	st, err := store.NewBoltStore(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st, db
}
func TestSessionSelectionAcrossPages(t *testing.T) {
	st, db := sessionSelectionFixture(t)
	check := func(t *testing.T, b *Backend) {
		var result SessionInitResult
		sessionFetchContext(b, "test", 2, true, &result)
		found := map[string]bool{}
		for _, m := range result.ProjectMemories {
			found[m.ID] = true
		}
		if !found["000000"] || !found["001598"] || found["001599"] {
			t.Fatalf("unexpected ranked project IDs: %v", found)
		}
		if len(result.RecentSessions) != 1 || result.RecentSessions[0].Memories[0].ID != "001599" {
			t.Fatalf("recent sessions: %+v", result.RecentSessions)
		}
	}
	t.Run("direct", func(t *testing.T) { check(t, &Backend{store: st, dbPath: db}) })
	t.Run("daemon", func(t *testing.T) {
		dir, err := os.MkdirTemp("", "aide-rpc-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(dir)
		socket := filepath.Join(dir, "s")
		srv := grpcapi.NewServer(st, db, socket, nil)
		go func() { _ = srv.Start() }()
		defer srv.Stop()
		deadline := time.Now().Add(3 * time.Second)
		for {
			client, err := grpcapi.NewClientWithSocket(socket)
			if err == nil {
				defer client.Close()
				check(t, &Backend{store: adapter.NewStoreAdapter(client), grpcClient: client, useGRPC: true, dbPath: db})
				return
			}
			if time.Now().After(deadline) {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
}
func BenchmarkSessionSelection1600(b *testing.B) {
	st, db := sessionSelectionFixture(b)
	backend := &Backend{store: st, dbPath: db}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var result SessionInitResult
		sessionFetchContext(backend, "test", 1, true, &result)
	}
}
