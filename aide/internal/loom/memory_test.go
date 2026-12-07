package loom

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/contextshare"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

func TestPersonalMemoryWriteAndWireReadBack(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	config := filepath.Join(home, ".aide", "config", "aide.json")
	if err := os.MkdirAll(filepath.Dir(config), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte(`{"loom":{"enabled":true,"default_store":"work","stores":{"work":{"path":"~/notes/work"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	wire := func(req personalcontext.Request, reply any) {
		t.Helper()
		input, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := run(nil, bytes.NewReader(input), &out); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out.Bytes(), reply); err != nil {
			t.Fatal(err)
		}
	}
	var caps personalcontext.Capabilities
	wire(personalcontext.Request{Method: personalcontext.CapabilitiesMethod}, &caps)
	if !reflect.DeepEqual(caps.Methods[personalcontext.MemoryAddMethod], []int{personalcontext.MemoryAddVersion}) {
		t.Fatalf("capabilities missing memory.add: %+v", caps)
	}
	cache := new(snapshotCache)
	before := cache.refresh(home)

	input := &personalcontext.MemoryAddInput{
		Category: memory.CategoryGotcha, Content: "My local debugger needs the full symbol path.\nKeep this line too.\n",
		Tags: []string{"project:aide", "source:user", "detail: local #1"},
	}
	var written personalcontext.MemoryAddResponse
	wire(personalcontext.Request{Method: personalcontext.MemoryAddMethod, Version: personalcontext.MemoryAddVersion, Memory: input}, &written)
	if written.Status != "created" || written.StoreID != "work" || written.ID == "" {
		t.Fatalf("unexpected memory write: %+v", written)
	}
	data, err := os.ReadFile(contextshare.MemoryPath(filepath.Join(home, "notes", "work"), written.ID))
	if err != nil {
		t.Fatal(err)
	}
	m, err := contextshare.ParseMemory(data)
	if err != nil || m.ID != written.ID || m.Category != input.Category || m.Content != input.Content ||
		!reflect.DeepEqual(m.Tags, input.Tags) || m.CreatedAt.IsZero() {
		t.Fatalf("stored Markdown lost memory fields: %+v %v", m, err)
	}
	after := contentOnly(cache.refresh(home))
	if after.Hash == before.Hash {
		t.Fatal("adding a memory did not change the collection")
	}
	records, diagnostics := personalcontext.DecodeRecords(after)
	if len(records) != 1 || len(diagnostics) != 0 || records[0].StoreID != "work" ||
		records[0].SourceID != "personal-memories:work" || records[0].Scope != memory.DecisionScopePersonal ||
		!reflect.DeepEqual(records[0].Memory, m) || !reflect.DeepEqual(records[0].Tags, input.Tags) {
		t.Fatalf("read-back lost source or memory metadata: %+v %v", records, diagnostics)
	}
	if _, err := addMemory(home, &personalcontext.MemoryAddInput{StoreID: "absent", Content: "No existing destination"}); err == nil {
		t.Fatal("unknown store was accepted")
	}
	if _, err := addMemory(home, &personalcontext.MemoryAddInput{Content: "Invalid tag", Tags: []string{"tag\n---"}}); err == nil {
		t.Fatal("invalid Markdown tag was accepted")
	}
}
