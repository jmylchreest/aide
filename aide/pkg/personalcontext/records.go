package personalcontext

import (
	"encoding/json"
	"fmt"
)

type ReadResult struct {
	Records     []Record
	Diagnostics []string
	Hash        string
	Cache       string
}

func DecodeRecords(response ListResponse) ([]Record, []string) {
	var diagnostics []string
	omitted := 0
	report := func(message string) {
		if len(diagnostics) < 12 {
			diagnostics = append(diagnostics, message)
		} else {
			omitted++
		}
	}
	sources := make(map[string]string)
	for _, source := range response.Sources {
		if !validLabel(source.ID) || sources[source.ID] != "" {
			report("personal context helper returned an invalid or duplicate source")
			continue
		}
		switch source.Status {
		case "ok", "empty", "partial", "failed":
			sources[source.ID] = source.Status
		default:
			report(fmt.Sprintf("personal source %q returned an unknown status", source.ID))
		}
		if source.Status == "partial" || source.Status == "failed" {
			report(fmt.Sprintf("personal source %q reported %s results", source.ID, source.Status))
		}
	}
	var records []Record
	for i, raw := range response.Records {
		var record Record
		if err := json.Unmarshal(raw, &record); err != nil || record.Validate() != nil ||
			(sources[record.SourceID] != "ok" && sources[record.SourceID] != "partial") {
			report(fmt.Sprintf("personal context helper returned an invalid record at index %d", i))
			continue
		}
		records = append(records, record)
	}
	if omitted > 0 {
		diagnostics = append(diagnostics, fmt.Sprintf("%d additional personal context diagnostics omitted", omitted))
	}
	return records, diagnostics
}
