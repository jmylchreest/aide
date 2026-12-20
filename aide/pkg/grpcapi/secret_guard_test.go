package grpcapi

import (
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/store"
)

func TestRejectedUpdateAndSecretAudit(t *testing.T) {
	db, err := store.NewCombinedStore(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := memoryServiceImpl{store: db}
	ctx := t.Context()
	created, err := svc.Add(ctx, &MemoryAddRequest{Content: "original"})
	if err != nil {
		t.Fatal(err)
	}
	id := created.Memory.Id
	if _, err := svc.Update(ctx, &MemoryAddRequest{Id: id, Content: "original", Tags: []string{"password=" + "blue-otter-42"}}); err == nil {
		t.Fatal("unsafe update succeeded")
	}
	m, err := db.GetMemory(id)
	if err != nil || m.Content != "original" {
		t.Fatal("lost original")
	}
	updated, err := svc.Update(ctx, &MemoryAddRequest{Id: id, Content: "edited password=ottercanary42"})
	if err != nil || updated.Memory.Content != "edited password=[REDACTED-SECRET]" {
		t.Fatal("update response was not sanitised")
	}
	report, err := svc.AuditSecrets(ctx, &AuditSecretsRequest{})
	if err != nil || report.Scanned != 1 || len(report.Issues) != 0 {
		t.Fatalf("audit: %v %v", report, err)
	}
}
