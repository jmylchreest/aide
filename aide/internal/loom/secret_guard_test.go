package loom

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/contextshare"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
	"github.com/jmylchreest/aide/aide/pkg/secrets"
)

func TestPersonalSecretGuard(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	config := filepath.Join(home, ".aide", "config")
	if err := os.MkdirAll(config, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "aide.json"), []byte("{\"loom\":{\"enabled\":true}}"), 0600); err != nil {
		t.Fatal(err)
	}
	bad := "password=" + "blue-otter-42"
	if _, err := addMemory(home, &personalcontext.MemoryAddInput{Content: bad}); err == nil {
		t.Fatal("accepted personal memory")
	}
	d := memory.Decision{Topic: "test", Decision: "safe", Details: bad, CreatedAt: time.Now()}
	md := contextshare.MarshalDecision(&d)
	if _, err := applyDecision(home, &personalcontext.ApplyInput{Markdown: string(md), Import: true}); err == nil {
		t.Fatal("accepted personal decision")
	}
	var report secrets.Report
	if err := AuditSecrets(&report); err != nil || report.Scanned != 0 {
		t.Fatalf("unexpected writes: %v %v", report, err)
	}
	path := contextshare.DecisionPath(filepath.Join(home, ".aide", "personal"), &d)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, md, 0600); err != nil {
		t.Fatal(err)
	}
	if err := AuditSecrets(&report); err != nil || len(report.Issues) != 1 {
		t.Fatalf("missing legacy decision: %v %v", report, err)
	}
}
