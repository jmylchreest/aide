// Package writeguard records final policy rejections at the operation boundary.
// Reads, audits, file scans and internal retries do not produce events.
package writeguard

import (
	"errors"
	"log"
	"os"

	"github.com/jmylchreest/aide/aide/pkg/observe"
	"github.com/jmylchreest/aide/aide/pkg/secrets"
)

type Operation string

const (
	TombstoneAdd    Operation = "tombstone_add"
	TombstoneImport Operation = "tombstone_import"
	TombstoneExport Operation = "tombstone_export"
	MemoryAdd       Operation = "memory_add"
	MemoryUpdate    Operation = "memory_update"
	DecisionSet     Operation = "decision_set"
	Promote         Operation = "instinct_promote"
	MemoryImport    Operation = "memory_import"
	MemoryExport    Operation = "memory_export"
	DecisionImport  Operation = "decision_import"
	DecisionExport  Operation = "decision_export"
)

type Reason string

const (
	Secret     Reason = "secret_detected"
	Timeout    Reason = "scan_timeout"
	Failure    Reason = "scan_failed"
	Validation Reason = "validation_failed"
)

type writer interface{ AddObserveEvent(*observe.Event) error }

func Check(target any, op Operation, record any) error {
	err := secrets.Check(record)
	if err != nil {
		RecordScanError(target, op, err)
	}
	return err
}

// Prepare sanitizes authored text. Imports and exports use Check to preserve
// the exact contents of shared records.
func Prepare(target any, op Operation, record any, fields ...*string) error {
	changed, err := secrets.Sanitize(record, fields...)
	if err != nil {
		RecordScanError(target, op, err)
	} else if changed {
		Redacted(target, op)
	}
	return err
}

func Redacted(target any, op Operation) {
	emit(target, op, Secret, observe.KindRedaction)
}

// RecordScanError can also run after a transaction rolls back. Recording inside
// the failed transaction would either deadlock or lose the event.
func RecordScanError(target any, op Operation, err error) {
	var rejected *secrets.RejectionError
	switch {
	case err == nil:
		return
	case errors.As(err, &rejected):
		Record(target, op, Secret)
	case errors.Is(err, secrets.ErrTimeout):
		Record(target, op, Timeout)
	default:
		Record(target, op, Failure)
	}
}

// Record is best effort. Only fixed labels are safe to persist or print.
func Record(target any, op Operation, reason Reason) {
	emit(target, op, reason, observe.KindRejection)
}

func emit(target any, op Operation, reason Reason, kind observe.Kind) {
	e := &observe.Event{Kind: kind, Name: string(op), Category: string(reason)}
	if !Known(e) {
		return
	}
	if debug := os.Getenv("AIDE_DEBUG"); debug == "1" || debug == "true" {
		log.Printf("writeguard %s operation=%s reason=%s", kind, op, reason)
	}
	if w, ok := target.(writer); ok {
		_ = w.AddObserveEvent(e)
	}
}

// Known validates both labels because clients can submit arbitrary observations.
func Known(e *observe.Event) bool {
	switch Operation(e.Name) {
	case MemoryAdd, MemoryUpdate, DecisionSet, Promote, MemoryImport, MemoryExport, DecisionImport, DecisionExport, TombstoneAdd, TombstoneImport, TombstoneExport:
	default:
		return false
	}
	switch Reason(e.Category) {
	case Secret, Timeout, Failure, Validation:
		return true
	}
	return false
}
