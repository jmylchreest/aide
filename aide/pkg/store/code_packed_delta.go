//go:build indicis_backend

package store

import (
	"time"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/oklog/ulid/v2"
)

// Keep matching conservative. A change to any new Symbol field will make
// this key different unless it is explicitly excluded here.
func exactSymbol(s code.Symbol) code.Symbol {
	s.ID = ""
	s.CreatedAt = time.Time{}
	return s
}

type projection struct {
	symbol     code.Symbol
	definition bool
}

func searchable(s code.Symbol) projection {
	// Body coordinates can affect the indexed definition field.
	def := hasDefinitionBody(&s)
	s = exactSymbol(s)
	s.StartLine, s.EndLine = 0, 0
	s.BodyStartLine, s.BodyEndLine = 0, 0
	s.Complexity = 0
	return projection{s, def}
}

// Reserve exact matches first so a moved duplicate cannot take the ID of
// an unchanged occurrence. Only a unique remaining pair can reuse an ID.
func packedSearchDelta(path string, old, current []*code.Symbol, deletes *[]string, upserts *[]*code.Symbol) int {
	var unmatched []*code.Symbol
	prior := make(map[code.Symbol][]*code.Symbol, len(old))
	for _, s := range old {
		k := exactSymbol(*s)
		prior[k] = append(prior[k], s)
	}
	for i, s := range current {
		s.FilePath = path
		k := exactSymbol(*s)
		if a := prior[k]; len(a) != 0 {
			current[i] = a[0]
			prior[k] = a[1:]
		} else {
			unmatched = append(unmatched, s)
		}
	}
	pending := make(map[projection]*code.Symbol)
	for _, group := range prior {
		for _, s := range group {
			k := searchable(*s)
			if _, exists := pending[k]; exists {
				pending[k] = nil
			} else {
				pending[k] = s
			}
		}
	}
	counts := make(map[projection]int)
	if len(pending) > 0 {
		for _, s := range unmatched {
			counts[searchable(*s)]++
		}
	}
	reused := 0
	for _, s := range unmatched {
		if len(pending) > 0 {
			k := searchable(*s)
			if prev := pending[k]; prev != nil && counts[k] == 1 {
				// The primary store must get the *new* body and positions.
				s.ID, s.CreatedAt = prev.ID, prev.CreatedAt
				delete(pending, k)
				reused++
				continue
			}
		}
		if s.ID == "" {
			s.ID = ulid.Make().String()
		}
		if s.CreatedAt.IsZero() {
			s.CreatedAt = time.Now()
		}
		*upserts = append(*upserts, s)
	}
	for _, group := range prior {
		for _, s := range group {
			if _, stale := pending[searchable(*s)]; stale {
				*deletes = append(*deletes, s.ID)
			}
		}
	}
	return reused
}
