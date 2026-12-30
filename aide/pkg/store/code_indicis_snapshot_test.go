//go:build indicis_backend

package store

import (
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/config"
)

// TestCodeSearchSnapshot samples real symbol names on a disposable checkout.
// Fragments can have many valid answers; this measures rediscovery of the
// sampled name, not the relevance of every result. Never log project strings.
func TestCodeSearchSnapshot(t *testing.T) {
	root := copyBenchmarkSnapshot(t, "code")
	t.Setenv("AIDE_CODE_EXPERIMENTAL_BACKEND", "")
	t.Setenv("AIDE_CODE_EXPERIMENTAL_COMPACT_REFS", "")
	loc, err := configuredCodeLocation(root, config.CodeConfig{})
	if err != nil {
		t.Fatal(err)
	}
	cs, err := loc.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	symbols, err := cs.ListAllSymbols(-1)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range symbols {
		if s.Name != "" && !strings.ContainsAny(s.Name, "* \t\n") {
			names = append(names, s.Name)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if len(names) == 0 {
		t.Fatal("no symbol names to benchmark")
	}
	rand.New(rand.NewSource(1745)).Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	t.Logf("backend=%s symbols=%d names=%d", loc.backend, len(symbols), len(names))
	for _, kind := range []string{"literal", "short", "prefix", "infix", "split"} {
		var first, found int
		var rr float64
		var elapsed []time.Duration
		for _, name := range names {
			if len(elapsed) == 400 {
				break
			}
			query := name
			r := []rune(name)
			opts := code.SearchOptions{Limit: 10}
			switch kind {
			case "literal":
				if len(r) < 6 {
					continue
				}
			case "short":
				if len(r) >= 6 {
					continue
				}
				opts.Limit = 1
			case "prefix":
				if len(r) < 9 {
					continue
				}
				query = string(r[:5])
			case "infix":
				if len(r) < 10 {
					continue
				}
				query = string(r[3:9])
			case "split":
				for j := 3; j+2 < len(r); j++ {
					if r[j] >= 'A' && r[j] <= 'Z' {
						query = string(r[:j]) + " " + string(r[j:])
						break
					}
				}
				if query == name {
					continue
				}
			}
			started := time.Now()
			hits, err := cs.SearchSymbols(query, opts)
			elapsed = append(elapsed, time.Since(started))
			if err != nil {
				t.Fatal(err)
			}
			for i, h := range hits {
				if h.Symbol.Name == name {
					if i == 0 {
						first++
					}
					found++
					rr += 1 / float64(i+1)
					break
				}
			}
		}
		if n := len(elapsed); n > 0 {
			slices.Sort(elapsed)
			t.Logf("%s n=%d top1=%d found=%d mrr=%.4f p50=%v p95=%v", kind, n, first, found, rr/float64(n), elapsed[n/2], elapsed[95*n/100])
		}
	}
}
