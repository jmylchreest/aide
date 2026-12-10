// Package loom reads and manages user-owned context sources.
package loom

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/jmylchreest/aide/aide/pkg/contextshare"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
)

const decisionsID = "personal-decisions"

type fileSource struct {
	Provider       string                 `json:"provider"`
	Sort           string                 `json:"sort"`
	Locale         string                 `json:"locale"`
	Format         string                 `json:"format"`
	WeightModifier int                    `json:"weight_modifier"`
	ID             string                 `json:"id"`
	Kind           string                 `json:"kind"`
	Path           string                 `json:"path"`
	Glob           string                 `json:"glob"`
	Scope          memory.DecisionScope   `json:"scope"`
	ScopeID        string                 `json:"scope_id"`
	Tags           []string               `json:"tags"`
	Precedence     *int                   `json:"precedence"`
	Context        memory.DecisionContext `json:"context"`
}

func Main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, input io.Reader, output io.Writer) error {
	if len(args) == 1 && args[0] == "watch" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		return watch(home)
	}
	req, err := loomRequest(args, input)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(output)
	switch {
	case req.Method == personalcontext.CapabilitiesMethod && req.Version == 0:
		return encoder.Encode(personalcontext.Capabilities{Features: []string{"diagnostics", "ordered_hashes", "if_none_match", "source_provenance"}, Methods: map[string][]int{
			personalcontext.ListMethod:      {personalcontext.ListVersion},
			personalcontext.StatusMethod:    {personalcontext.StatusVersion},
			personalcontext.PromptMethod:    {personalcontext.PromptVersion},
			personalcontext.ApplyMethod:     {personalcontext.ApplyVersion, personalcontext.ApplyStoreVersion},
			personalcontext.MemoryAddMethod: {personalcontext.MemoryAddVersion},
		}})
	case req.Method == personalcontext.ApplyMethod && (req.Version == personalcontext.ApplyVersion || req.Version == personalcontext.ApplyStoreVersion):
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		var response personalcontext.ApplyResponse
		if req.Version == personalcontext.ApplyVersion && req.Apply != nil && req.Apply.StoreID != "" {
			err = errors.New("explicit store_id requires decision.apply version 2")
		} else {
			response, err = applyDecision(home, req.Apply)
		}
		if err != nil {
			response = personalcontext.ApplyResponse{Status: "rejected", Error: err.Error()}
		}
		response.Version = req.Version
		return encoder.Encode(response)
	case req.Method == personalcontext.MemoryAddMethod && req.Version == personalcontext.MemoryAddVersion:
		response, err := AddMemory(req.Memory)
		if err != nil {
			response = personalcontext.MemoryAddResponse{Version: personalcontext.MemoryAddVersion, Status: "rejected", Error: err.Error()}
		}
		return encoder.Encode(response)
	case req.Method == personalcontext.ListMethod && req.Version == personalcontext.ListVersion,
		req.Method == personalcontext.StatusMethod && req.Version == personalcontext.StatusVersion,
		req.Method == personalcontext.PromptMethod && req.Version == personalcontext.PromptVersion:
		return writeLoomRead(req, len(args) > 0, output, encoder)
	default:
		return errors.New("unsupported Loom operation or version")
	}
}

func writeLoomRead(req personalcontext.Request, human bool, output io.Writer, encoder *json.Encoder) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	response := new(snapshotCache).refresh(home)
	if human {
		for _, diagnostic := range response.Diagnostics {
			fmt.Fprintln(os.Stderr, diagnostic)
		}
	}
	if !req.Diagnostics {
		response = contentOnly(response)
	}
	switch req.Method {
	case personalcontext.StatusMethod:
		return encoder.Encode(personalcontext.Status{Version: personalcontext.StatusVersion, Hash: response.Hash, Sources: response.Sources, Diagnostics: response.Diagnostics})
	case personalcontext.PromptMethod:
		markdown := promptMarkdown(response)
		if human {
			_, err := io.WriteString(output, markdown)
			return err
		}
		return encoder.Encode(personalcontext.PromptResponse{Version: personalcontext.PromptVersion, Markdown: markdown, Diagnostics: response.Diagnostics})
	}
	if req.IfNoneMatch != "" && req.IfNoneMatch == response.Hash {
		return encoder.Encode(personalcontext.ListResponse{
			Version: personalcontext.ListVersion, Hash: response.Hash, NotModified: true,
			Records: []json.RawMessage{}, Sources: []personalcontext.Source{},
			Diagnostics: response.Diagnostics,
		})
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		return err
	}
	if len(encoded)+1 > personalcontext.MaxResponse {
		return errors.New("personal context exceeds the response size limit")
	}
	_, err = output.Write(append(encoded, '\n'))
	return err
}

func loomRequest(args []string, input io.Reader) (personalcontext.Request, error) {
	var req personalcontext.Request
	switch {
	case len(args) == 0:
		data, err := io.ReadAll(io.LimitReader(input, personalcontext.MaxRequest+1))
		if err != nil || len(data) > personalcontext.MaxRequest || json.Unmarshal(data, &req) != nil {
			return req, errors.New("invalid Loom request")
		}
	default:
		switch args[0] {
		case "list":
			req.Method, req.Version = personalcontext.ListMethod, personalcontext.ListVersion
		case "status":
			req.Method, req.Version = personalcontext.StatusMethod, personalcontext.StatusVersion
		case "prompt":
			req.Method, req.Version = personalcontext.PromptMethod, personalcontext.PromptVersion
		}
		req.Diagnostics = len(args) == 2 && args[1] == "--diagnostics"
		if req.Method == "" || (len(args) > 1 && !req.Diagnostics) {
			return req, errors.New("usage: aide-loom [watch | list [--diagnostics] | status [--diagnostics] | prompt [--diagnostics]]")
		}
	}
	return req, nil
}

func listContext(inputs sourceInputs) personalcontext.ListResponse {
	response := personalcontext.ListResponse{Version: personalcontext.ListVersion, Records: []json.RawMessage{}, Sources: []personalcontext.Source{}}
	response.Diagnostics = slices.Clone(inputs.Diagnostics)
	remaining := personalcontext.MaxResponse / 2
	appendSource := func(id, status string, records []personalcontext.Record) {
		for _, record := range records {
			data, err := json.Marshal(record)
			if err != nil || len(data)+1 > remaining || len(response.Records) >= 512 {
				status = "partial"
				break
			}
			response.Records = append(response.Records, data)
			remaining -= len(data) + 1
		}
		response.Sources = append(response.Sources, personalcontext.Source{ID: id, Status: status})
	}

	for _, managed := range inputs.Managed {
		sourceID := decisionSourceID(managed.ID)
		records, status, diagnostics := decisionRecords(sourceID, managed.ID, managed.DecisionInputs)
		appendSource(sourceID, status, records)
		for _, diagnostic := range diagnostics {
			response.Diagnostics = addDiagnostic(response.Diagnostics, "%s", diagnostic)
		}
	}

	for _, managed := range inputs.Managed {
		if len(managed.Memories) == 0 && !managed.MemoriesFailed {
			continue
		}
		sourceID := memorySourceID(managed.ID)
		records, status, diagnostics := memoryRecords(sourceID, managed)
		appendSource(sourceID, status, records)
		for _, diagnostic := range diagnostics {
			response.Diagnostics = addDiagnostic(response.Diagnostics, "%s", diagnostic)
		}
	}

	if inputs.ConfigFailed {
		appendSource("loom-config", "failed", nil)
	}
	for _, source := range inputs.Files {
		var records []personalcontext.Record
		failed := source.Failed
		latest := make(map[string]int)
		for _, file := range source.Matches {
			data, err := readConfiguredFile(file)
			if err == nil {
				var record personalcontext.Record
				record, err = decodeFile(source.fileSource, file.Relative, data)
				if err == nil {
					if strings.TrimSpace(record.Content) == "" {
						continue
					}
					if record.Kind == "guidance" || record.Kind == "reference" {
						record.SourceFileID = personalcontext.SourceFileID(file.ResolvedPath)
					}
					if record.Kind == "decision" {
						if index, found := latest[record.Topic]; found {
							current, _ := time.Parse(time.RFC3339Nano, record.CreatedAt)
							previous, _ := time.Parse(time.RFC3339Nano, records[index].CreatedAt)
							if current.After(previous) {
								records[index] = record
							}
							continue
						}
						latest[record.Topic] = len(records)
					}
					records = append(records, record)
					continue
				}
			}
			failed = true
			response.Diagnostics = addDiagnostic(response.Diagnostics, "source %q skipped %q: %v", source.ID, file.Relative, err)
		}
		appendSource(source.ID, sourceStatus(len(records), failed), records)
	}
	response.SetHashes()
	return response
}

func decodeFile(source fileSource, relative string, data []byte) (personalcontext.Record, error) {
	record := personalcontext.Record{
		Kind: source.Kind, SourceID: source.ID, SourcePath: relative, Content: string(data),
		WeightModifier: source.WeightModifier, DecisionContext: source.Context, Precedence: source.Precedence,
		DecisionMetadata: memory.DecisionMetadata{Scope: source.Scope, ScopeID: source.ScopeID, Tags: source.Tags},
	}
	if record.Scope == "" {
		record.Scope = memory.DecisionScopePersonal
	}
	record.SourceScope, record.SourceScopeID = record.Scope, record.ScopeID
	fields, err := decodeFrontmatter(source, data, &record)
	if err != nil {
		return record, err
	}
	_, topic := fields["topic"]
	_, decision := fields["decision"]
	_, id := fields["id"]
	_, category := fields["category"]
	switch {
	case source.Kind == "decision" || (source.Kind != "memory" && topic && decision):
		d, err := contextshare.ParseDecision(data)
		if err != nil {
			return record, errors.New("invalid decision Markdown")
		}
		record.Kind, record.Topic, record.Content = "decision", d.Topic, d.Decision
		record.Rationale, record.Details, record.DecisionContext = d.Rationale, d.Details, d.DecisionContext
		record.CreatedAt, record.DecidedBy, record.Precedence = d.CreatedAt.UTC().Format(time.RFC3339Nano), d.DecidedBy, &d.Precedence
		record.References, record.Checkout = d.References, d.Checkout
		record.Tags = append(slices.Clone(record.Tags), d.Tags...)
		if d.Scope != "" {
			record.Scope, record.ScopeID = d.Scope, d.ScopeID
		}
	case source.Kind == "memory" || (id && category):
		m, err := contextshare.ParseMemory(data)
		if err != nil {
			return record, errors.New("invalid memory Markdown")
		}
		record.Kind, record.Memory, record.Content = "memory", m, m.Content
		record.CreatedAt = m.CreatedAt.UTC().Format(time.RFC3339Nano)
		record.Tags = append(slices.Clone(record.Tags), m.Tags...)
	case record.Kind == "":
		record.Kind = "reference"
	}
	if strings.TrimSpace(record.Content) != "" {
		if err := record.Validate(); err != nil {
			return record, err
		}
	}
	return record, nil
}

func decodeFrontmatter(source fileSource, data []byte, record *personalcontext.Record) (map[string]yaml.Node, error) {
	var fields map[string]yaml.Node
	front, body, hasFrontmatter := markdownParts(data)
	if !hasFrontmatter && bytes.HasPrefix(bytes.TrimSpace(data), []byte("---")) &&
		(source.Format == "claude-rules" || source.Kind == "decision" || source.Kind == "memory" ||
			bytes.Contains(data, []byte("\ncreated_at:"))) {
		return nil, errors.New("unterminated frontmatter")
	}
	if hasFrontmatter {
		if err := yaml.Unmarshal(front, &fields); err != nil {
			if source.Format == "claude-rules" || source.Kind == "decision" || source.Kind == "memory" ||
				bytes.Contains(front, []byte("created_at:")) {
				return nil, errors.New("invalid frontmatter")
			}
		} else if source.Format == "claude-rules" {
			if paths, exists := fields["paths"]; exists {
				var values []string
				if err := paths.Decode(&values); err != nil || len(values) == 0 {
					return nil, errors.New("invalid rule paths")
				}
				if record.Applicability != nil {
					return nil, errors.New("set rule applicability in one place")
				}
				record.Applicability = &memory.Applicability{Kind: "context", AnyOf: []memory.ApplicabilitySelector{{Paths: values}}}
			}
			record.Content = string(body)
		}
	}
	return fields, nil
}

func markdownParts(data []byte) (front, body []byte, ok bool) {
	// Frontmatter detection is deliberately separate from the portable codecs.
	lines := bytes.SplitAfter(data, []byte("\n"))
	if len(lines) < 2 || string(bytes.TrimSpace(lines[0])) != "---" {
		return nil, nil, false
	}
	for i := 1; i < len(lines); i++ {
		if string(bytes.TrimSpace(lines[i])) == "---" {
			return bytes.Join(lines[1:i], nil), bytes.Join(lines[i+1:], nil), true
		}
	}
	return nil, nil, false
}

func decisionRecords(sourceID, storeID string, inputs sourceInputs) ([]personalcontext.Record, string, []string) {
	latest, diagnostics := latestPersonalDecisions(inputs, sourceID)
	topics := make([]string, 0, len(latest))
	for topic := range latest {
		topics = append(topics, topic)
	}
	sort.Strings(topics)
	records := make([]personalcontext.Record, 0, len(topics))
	for _, topic := range topics {
		d := latest[topic]
		metadata := d.DecisionMetadata
		if metadata.Scope == "" {
			metadata.Scope = memory.DecisionScopePersonal
		}
		records = append(records, personalcontext.Record{
			Kind: "decision", StoreID: storeID, SourceID: sourceID, SourceScope: memory.DecisionScopePersonal, Topic: d.Topic, Content: d.Decision,
			Rationale: d.Rationale, Details: d.Details, DecisionContext: d.DecisionContext,
			DecisionMetadata: metadata, CreatedAt: d.CreatedAt.UTC().Format(time.RFC3339Nano),
			DecidedBy: d.DecidedBy, Precedence: &d.Precedence, References: d.References, Checkout: d.Checkout,
		})
	}
	return records, sourceStatus(len(records), len(diagnostics) > 0), diagnostics
}

func sourceStatus(count int, failed bool) string {
	switch {
	case failed && count == 0:
		return "failed"
	case failed:
		return "partial"
	case count == 0:
		return "empty"
	default:
		return "ok"
	}
}

func latestPersonalDecisions(inputs sourceInputs, sourceID string) (map[string]*memory.Decision, []string) {
	latest := make(map[string]*memory.Decision)
	var diagnostics []string
	if inputs.DecisionsFailed {
		diagnostics = addDiagnostic(diagnostics, "personal decision scan incomplete for %q", sourceID)
	}
	for _, file := range inputs.Decisions {
		data, err := readFile(file.Path)
		if err != nil {
			diagnostics = addDiagnostic(diagnostics, "source %q skipped %q: %v", sourceID, file.Relative, err)
			continue
		}
		d, err := contextshare.ParseDecision(data)
		if err != nil || d.Validate(d.Topic) != nil {
			diagnostics = addDiagnostic(diagnostics, "source %q skipped %q: invalid decision Markdown", sourceID, file.Relative)
			continue
		}
		if previous := latest[d.Topic]; previous == nil || d.CreatedAt.After(previous.CreatedAt) {
			latest[d.Topic] = d
		}
	}
	return latest, diagnostics
}

func readConfiguredFile(file observedFile) ([]byte, error) {
	if file.Error != "" {
		return nil, errors.New(file.Error)
	}
	resolved, err := filepath.EvalSymlinks(file.Path)
	if err != nil {
		return nil, err
	}
	if resolved != file.ResolvedPath {
		return nil, errors.New("source path changed during discovery")
	}
	if executableSuffix(file.Path) {
		return nil, errors.New("expected a regular, non-executable file")
	}
	// Open the verified target. readFile checks its type, permissions and identity.
	return readFile(resolved)
}

func readFile(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 != 0 || executableSuffix(path) {
		return nil, errors.New("expected a regular, non-executable file")
	}
	f, err := openSource(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Mode().Perm()&0o111 != 0 {
		return nil, errors.New("file changed during open")
	}
	const limit = personalcontext.MaxDecisionMarkdown
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if len(data) > limit {
		return nil, errors.New("personal source is too large")
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, errors.New("expected UTF-8 text without NUL bytes")
	}
	return data, err
}

func executableSuffix(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".com", ".bat", ".cmd", ".ps1", ".msi", ".scr":
		return true
	}
	return false
}
