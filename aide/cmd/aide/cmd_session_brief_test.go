package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/memory"
)

func TestBriefProjection(t *testing.T) {
	rule := SessionDecision{Topic: "paths", Value: "Use portable paths.", OriginKind: "parent", OriginName: "workspace", Rationale: "Old scripts broke.", Details: "Use path.join."}
	rule.Supersedes = []string{"old"}
	rule.Assessment = projectDecisionText(rule)
	override := SessionDecision{Topic: "always", Value: "Check access.", Precedence: 100, Rationale: "Except local fixtures."}
	overlap := SessionDecision{Topic: "conflict", Value: "Project", Assessment: "Project with a conflicting personal default", Rationale: "preserve"}
	input := SessionInitResult{
		Decisions:      []SessionDecision{rule, override, overlap},
		GlobalMemories: []SessionMemory{{ID: "global", Content: "Prefer Go."}},
		ProjectMemories: []SessionMemory{
			{ID: "one", Content: strings.Repeat("history ", 200), Category: "learning"},
			{ID: "two", Content: "old evidence"}, {ID: "three", Content: "recent event"}, {ID: "four", Content: "other"},
			{ID: "personal", LoomOrigin: &loomOrigin{SourceID: "private"}, Content: "Keep this entire observation."},
		},
		RecentSessions: []*SessionGroup{{SessionID: "latest", Memories: []*memory.Memory{{ID: "prev", Content: strings.Repeat("previous ", 150)}}}, {SessionID: "older"}},
		CodebaseMap:    []SessionModule{{Name: "api"}, {}, {}, {}, {}},
	}
	before, _ := json.Marshal(input)
	got := sessionBrief(input)
	after, _ := json.Marshal(input)
	if string(before) != string(after) {
		t.Fatal("brief mutated the full snapshot")
	}
	if !got.Brief || len(got.Decisions) != 3 {
		t.Fatalf("lost decisions %+v", got)
	}
	d := got.Decisions[0]
	if d.Value != "Use portable paths." || !strings.Contains(d.Assessment, "workspace") || !strings.Contains(d.Assessment, "old") || strings.Contains(d.Assessment, "scripts") || d.Rationale != "" || !d.Expandable || d.Details != "" {
		t.Fatalf("unexpected rule %+v", d)
	}
	if got.Decisions[1].Rationale != "Except local fixtures." || got.Decisions[2].Assessment != overlap.Assessment {
		t.Fatal("lost override or overlap")
	}
	if !got.ProjectMemoryOverflow || len(got.ProjectMemories) != 4 || got.ProjectMemories[0].ID != "one" || len(got.ProjectMemories[0].Content) > 140 || got.ProjectMemories[3].Content != "Keep this entire observation." || got.GlobalMemories[0].Content != "Prefer Go." {
		t.Fatalf("unexpected memory selection %+v", got.ProjectMemories)
	}
	if len(got.RecentSessions) != 1 || len(got.RecentSessions[0].Memories[0].Content) > 140 || got.RecentSessions[0].Memories[0].ID != "prev" || len(got.CodebaseMap) != 4 || got.CodebaseMap[0].Name != "api" {
		t.Fatal("expected bounded history and code map")
	}
}

func TestBriefSessionCLI(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", t.TempDir())
	db := computeDBPath(root)
	if err := os.MkdirAll(filepath.Dir(db), 0700); err != nil {
		t.Fatal(err)
	}
	b, err := NewBackend(db)
	if err != nil {
		t.Fatal(err)
	}
	_, err = b.SetDecision("os", "Portable paths", "Past failures", "Use path.join", "test", nil, nil)
	b.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][]string{{"context", "--brief"}, {"init", "--brief"}, {"context"}} {
		text := captureStdout(t, func() {
			if err := cmdSession(db, tc); err != nil {
				t.Fatal(err)
			}
		})
		var result SessionInitResult
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			t.Fatal(err)
		}
		brief := len(tc) > 1
		if result.Brief != brief || !strings.Contains(text, "Portable paths") || strings.Contains(text, "Past failures") == brief {
			t.Fatalf("%v unexpected %s", tc, text)
		}
	}
}
