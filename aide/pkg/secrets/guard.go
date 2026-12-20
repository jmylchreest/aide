package secrets

import (
	"fmt"
	"reflect"
)

// RejectionError deliberately contains only static names, never text supplied by the caller.
type RejectionError struct{ Field, Rule string }

func (e *RejectionError) Error() string {
	return fmt.Sprintf("possible secret in %s (%s), replace the value with a secret reference", e.Field, e.Rule)
}

// Each field is its own document. Never let quotes, YAML indentation or
// command arguments in one field determine the boundaries in another.
type recordField struct {
	name string
	text string
	ptr  *string
	hits []Match
}

// Check inspects all exported strings, including nested metadata.
func Check(record any) error {
	_, err := inspect(record)
	return err
}

func inspect(record any) ([]recordField, error) {
	var fields []recordField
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
			f := recordField{name: field, text: v.String()}
			if v.CanAddr() {
				f.ptr, _ = v.Addr().Interface().(*string)
			}
			fields = append(fields, f)
		}
	}
	visit(reflect.ValueOf(record), "content")
	var rejection error
	for i := range fields {
		f := &fields[i]
		hits, err := offline.scan([]byte(f.text))
		if err != nil {
			return nil, err
		}
		f.hits = hits
		if len(hits) > 0 && rejection == nil {
			rejection = &RejectionError{f.name, hits[0].RuleID}
		}
	}
	return fields, rejection
}
