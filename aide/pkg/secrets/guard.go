package secrets

import (
	"fmt"
	"reflect"
	"strings"
)

// RejectionError deliberately contains only static names, never text supplied by the caller.
type RejectionError struct{ Field, Rule string }

func (e *RejectionError) Error() string {
	return fmt.Sprintf("possible secret in %s (%s), replace the value with a secret reference", e.Field, e.Rule)
}

// Check scans exported text, including nested metadata, in one pass per record.
// Scanning the original strings preserves quotes and multiline key boundaries.
func Check(record any) error {
	_, _, err := inspect(record, nil)
	return err
}

func inspect(record any, offsets map[*string]int) (string, []Match, error) {
	var text strings.Builder
	type span struct {
		end   int
		field string
	}
	var fields []span
	line := 0
	var visit func(reflect.Value, string)
	visit = func(v reflect.Value, field string) {
		switch v.Kind() { //nolint:exhaustive // Only strings and containers can hold credential text.
		case reflect.Pointer, reflect.Interface:
			visit(v.Elem(), field)
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				f := v.Type().Field(i)
				if f.IsExported() {
					visit(v.Field(i), f.Name)
				}
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < v.Len(); i++ {
				visit(v.Index(i), field)
			}
		case reflect.Map:
			it := v.MapRange()
			for it.Next() {
				visit(it.Key(), field)
				visit(it.Value(), field)
			}
		case reflect.String:
			if v.Len() == 0 {
				return
			}
			// Keep byte offsets for editable fields so redaction can apply the
			// actual scanner spans without searching for the field text.
			if offsets != nil && v.CanAddr() {
				if ptr, ok := v.Addr().Interface().(*string); ok {
					offsets[ptr] = text.Len()
				}
			}
			text.WriteString(v.String())
			text.WriteByte('\n')
			line += 1 + strings.Count(v.String(), "\n")
			fields = append(fields, span{line, field})
		}
	}
	visit(reflect.ValueOf(record), "content")
	hits, err := offline.scan([]byte(text.String()))
	if err != nil {
		return "", nil, err
	}
	if len(hits) == 0 {
		return text.String(), nil, nil
	}
	field := "content"
	for _, f := range fields {
		if f.end >= hits[0].Line {
			field = f.field
			break
		}
	}
	return text.String(), hits, &RejectionError{field, hits[0].RuleID}
}
