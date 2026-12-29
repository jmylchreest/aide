package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMemoryDiscovery(t *testing.T) {
	for _, mode := range []string{"direct", "daemon"} {
		t.Run(mode, func(t *testing.T) {
			db := filepath.Join(t.TempDir(), "memory.db")
			if mode == "daemon" {
				db = startDaemonForTest(t)
			}
			b, err := NewBackend(db)
			if err != nil {
				t.Fatal(err)
			}
			if b.UsingGRPC() != (mode == "daemon") {
				t.Fatalf("wrong backend for %s", mode)
			}
			content := "kestrel\n  sighting " + strings.Repeat("雀", 160) + " final detail"
			for _, m := range []*memory.Memory{
				{ID: "01", Category: memory.CategoryLearning, Content: "kestrel"},
				{ID: "02", Category: memory.CategoryGotcha, Content: "kestrel", Tags: []string{"forget"}},
				{ID: "03", Category: memory.CategoryGotcha, Content: content, Tags: []string{"birds"}, CreatedAt: time.Date(2026, 4, 17, 2, 0, 0, 0, time.UTC)},
			} {
				if err := b.Store().AddMemory(m); err != nil {
					t.Fatal(err)
				}
			}
			preview := "kestrel sighting " + strings.Repeat("雀", 100) + "..."
			checkPreview := func(got string) {
				t.Helper()
				want := "[gotcha] 2026-04-17 03: " + preview
				if strings.TrimSpace(got) != want {
					t.Errorf("got %q, want %q", got, want)
				}
			}
			t.Run("MCP", func(t *testing.T) {
				s := newMCPServer(&mcpBackend{store: b.Store(), grpcClient: b.grpcClient})
				impl := &mcp.Implementation{Name: "memory-test", Version: "1"}
				s.server = mcp.NewServer(impl, nil)
				s.registerMemoryTools()
				st, ct := mcp.NewInMemoryTransports()
				server, err := s.server.Connect(t.Context(), st, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer server.Close()
				client, err := mcp.NewClient(impl, nil).Connect(t.Context(), ct, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer client.Close()
				call := func(name string, args map[string]any, wantErr bool) string {
					t.Helper()
					result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
					if err != nil || result.IsError != wantErr {
						t.Errorf("%s: %v %s", name, err, extractText(result))
					}
					return extractText(result)
				}
				checkPreview(call("memory_list", map[string]any{"category": "gotcha", "compact": true, "limit": 1}, false))
				checkPreview(call("memory_search", map[string]any{"query": "kestrel", "category": "gotcha", "compact": true, "limit": 1}, false))
				var full memory.Memory
				got := call("memory_get", map[string]any{"id": "03"}, false)
				if err := json.Unmarshal([]byte(got), &full); err != nil || full.Content != content || full.ID != "03" || full.AccessCount != 0 {
					t.Errorf("bad expansion %s: %v", got, err)
				}
				for _, id := range []string{"", "02", "missing"} {
					call("memory_get", map[string]any{"id": id}, true)
				}
				// Full reads asynchronously update ranking. Browsing two previews
				// followed by one expansion should count as exactly one read.
				deadline := time.Now().Add(2 * time.Second)
				for {
					m, err := b.Store().GetMemory("03")
					if err != nil || m == nil {
						t.Fatalf("checking access count: %v", err)
					}
					if m.AccessCount == 1 {
						break
					}
					if m.AccessCount > 1 || time.Now().After(deadline) {
						t.Fatalf("got access count %d, want 1", m.AccessCount)
					}
					time.Sleep(time.Millisecond)
				}
			})
			if err := b.Close(); err != nil {
				t.Fatal(err)
			}
			cli := func(args ...string) string {
				t.Helper()
				return captureStdout(t, func() {
					if err := cmdMemoryDispatcher(db, args); err != nil {
						t.Error(err)
					}
				})
			}
			for _, args := range [][]string{{"list", "--tags=birds"}, {"search", "kestrel"}} {
				args = append(args, "--compact", "--category=gotcha", "--limit=1")
				checkPreview(cli(args...))
				out := cli(append(args, "--json")...)
				var rows []map[string]string
				if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 || len(rows[0]) != 4 ||
					rows[0]["id"] != "03" || rows[0]["preview"] != preview || rows[0]["category"] != "gotcha" ||
					rows[0]["createdAt"] != "2026-04-17T02:00:00Z" {
					t.Errorf("bad compact JSON %s: %v", out, err)
				}
			}
			if out := cli("search", "kestrel", "--compact", "--category=blocker", "--json"); strings.TrimSpace(out) != "[]" {
				t.Errorf("expected JSON empty array, got %s", out)
			}
		})
	}
}
