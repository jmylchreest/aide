package loom

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jmylchreest/aide/aide/pkg/writeguard"

	"github.com/jmylchreest/aide/aide/pkg/contextshare"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
	"github.com/oklog/ulid/v2"
)

func AddMemory(input *personalcontext.MemoryAddInput) (personalcontext.MemoryAddResponse, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return personalcontext.MemoryAddResponse{}, err
	}
	return addMemory(home, input)
}

func addMemory(home string, input *personalcontext.MemoryAddInput) (personalcontext.MemoryAddResponse, error) {
	result := personalcontext.MemoryAddResponse{Version: personalcontext.MemoryAddVersion}
	if input == nil || strings.TrimSpace(input.Content) == "" ||
		!utf8.ValidString(input.Content) || strings.ContainsRune(input.Content, 0) {
		return result, errors.New("personal memory requires nonempty UTF-8 text without NUL bytes")
	}
	category := input.Category
	if category == "" {
		category = memory.CategoryLearning
	}
	if !memory.IsValidCategory(category) || memory.IsReservedCategory(category) {
		return result, fmt.Errorf("invalid personal memory category %q", category)
	}
	if err := (memory.DecisionMetadata{Tags: input.Tags}).ValidateMetadata(); err != nil {
		return result, err
	}
	if slices.Contains(input.Tags, "project:") {
		return result, errors.New("project tags require a project name")
	}

	id := ulid.Make()
	created := ulid.Time(id.Time()).UTC()
	m := &memory.Memory{
		ID: id.String(), Category: category, Content: input.Content,
		Tags: input.Tags, CreatedAt: created, UpdatedAt: created,
	}
	if err := writeguard.Prepare(nil, writeguard.MemoryAdd, m, &m.Content); err != nil {
		return result, err
	}
	data := contextshare.MarshalMemory(m)
	if len(data) > personalcontext.MaxDecisionMarkdown {
		return result, errors.New("personal memory Markdown exceeds the size limit")
	}
	storeID, path, err := personalStoreDestination(home, input.StoreID)
	if err != nil {
		return result, err
	}
	result.Status, err = publishStoreMarkdown(path, contextshare.MemoryPath(".", m.ID), data)
	if err != nil {
		return result, err
	}
	result.ID, result.StoreID = m.ID, storeID
	return result, nil
}

func memorySourceID(storeID string) string {
	if storeID == defaultDecisionStore {
		return "personal-memories"
	}
	return "personal-memories:" + storeID
}

func memoryRecords(sourceID string, managed observedStore) ([]personalcontext.Record, string, []string) {
	var diagnostics []string
	if managed.MemoriesFailed {
		diagnostics = addDiagnostic(diagnostics, "personal memory scan incomplete for %q", sourceID)
	}
	records := make([]personalcontext.Record, 0, len(managed.Memories))
	source := fileSource{ID: sourceID, Kind: "memory", Scope: memory.DecisionScopePersonal}
	for _, file := range managed.Memories {
		data, err := readFile(file.Path)
		if err == nil {
			var record personalcontext.Record
			record, err = decodeFile(source, file.Relative, data)
			if err == nil {
				record.StoreID = managed.ID
				records = append(records, record)
				continue
			}
		}
		diagnostics = addDiagnostic(diagnostics, "source %q skipped %q: %v", sourceID, file.Relative, err)
	}
	slices.SortStableFunc(records, func(a, b personalcontext.Record) int {
		return b.Memory.CreatedAt.Compare(a.Memory.CreatedAt)
	})
	return records, sourceStatus(len(records), len(diagnostics) > 0), diagnostics
}
