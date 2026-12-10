package contextshare

import (
	"reflect"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/memory"
)

func TestPortableMemoryMetadata(t *testing.T) {
	original := memory.Memory{
		ID: "record", Category: memory.CategoryLearning, Content: "# Note\n\n---\nProse.\n",
		Tags: []string{"tests", "project:aide"}, Priority: 0.75, Plan: "release: checklist", Agent: "reviewer",
		CreatedAt: time.Date(2026, 1, 2, 3, 4, 5, 123, time.UTC),
		UpdatedAt: time.Date(2026, 1, 2, 4, 5, 6, 123, time.UTC),
	}
	got, err := ParseMemory(MarshalMemory(&original))
	if err != nil || !reflect.DeepEqual(got, &original) {
		t.Fatalf("memory Markdown lost portable metadata: %+v, %v", got, err)
	}
}
