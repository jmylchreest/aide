//go:build indicis_backend

package store

import "fmt"

// Hold one view across the visit. A new publication must not pair names
// from older pages with paths from a newer catalog.
func (d *packedData) visitDefinitions(visit func(name, path string)) error {
	for _, path := range d.paths() {
		info := d.files[path]
		if info.S == 0 {
			continue
		}
		rows, err := d.storedSyms(path, info)
		if err != nil {
			return err
		}
		for i := range rows {
			visit(rows[i].Name, path)
		}
	}
	return nil
}

// The module graph needs only the symbol and import classification. Avoid
// expanding timestamps, source context and coordinates for every reference.
func (d *packedData) moduleReferences(path string) ([]ModuleReference, error) {
	info := d.files[path]
	var rows []struct {
		ID   string `json:"id"`
		Name string `json:"symbol"`
		Kind string `json:"kind"`
		Path string `json:"file"`
	}
	if err := d.read("references", path, info.RC, &rows); err != nil {
		return nil, err
	}
	if len(rows) != info.R {
		return nil, fmt.Errorf("wrong reference count for %q", path)
	}
	refs := make([]ModuleReference, len(rows))
	for i, row := range rows {
		if row.ID == "" || row.Path != "" {
			return nil, fmt.Errorf("invalid reference row for %q", path)
		}
		refs[i] = ModuleReference{Name: row.Name, Import: row.Kind == "import"}
	}
	return refs, nil
}
