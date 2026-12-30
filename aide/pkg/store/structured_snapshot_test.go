//go:build indicis_backend

package store

import (
	"crypto/sha256"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

// TestStructuredSnapshot probes a private, offline AIDE_BENCH_SNAPSHOT. The
// labels measure lookup and title coverage, not human judgments of relevance.
// Never log terms, returned rows or errors that might contain project data.
func TestStructuredSnapshot(t *testing.T) {
	t.Run("findings", func(t *testing.T) {
		s, err := NewFindingsStore(copyBenchmarkSnapshot(t, "findings"))
		if err != nil {
			t.Fatal("opening findings failed")
		}
		defer s.Close()
		row := func(f *findings.Finding) snapshotLabel {
			return snapshotLabel{f.Title, f.Title, f.FilePath, f.Analyzer}
		}
		list := func(path, analyzer string, limit int) ([]snapshotLabel, error) {
			entries, e := s.ListFindings(findings.SearchOptions{Limit: limit, FilePath: path, Analyzer: analyzer})
			labels := make([]snapshotLabel, len(entries))
			for i, r := range entries {
				labels[i] = row(r)
			}
			return labels, e
		}
		checkStructuredSnapshot(t, list, func(text, path string) ([]snapshotLabel, error) {
			hits, e := s.SearchFindings(text, findings.SearchOptions{Limit: 10, FilePath: path})
			labels := make([]snapshotLabel, len(hits))
			for i, r := range hits {
				labels[i] = row(r.Finding)
			}
			return labels, e
		})
	})
	t.Run("survey", func(t *testing.T) {
		s, err := NewSurveyStore(copyBenchmarkSnapshot(t, "survey"))
		if err != nil {
			t.Fatal("opening survey failed")
		}
		defer s.Close()
		row := func(e *survey.Entry) snapshotLabel { return snapshotLabel{e.Name, e.Title, e.FilePath, e.Analyzer} }
		list := func(path, analyzer string, limit int) ([]snapshotLabel, error) {
			entries, e := s.ListEntries(survey.SearchOptions{Limit: limit, FilePath: path, Analyzer: analyzer})
			labels := make([]snapshotLabel, len(entries))
			for i, r := range entries {
				labels[i] = row(r)
			}
			return labels, e
		}
		checkStructuredSnapshot(t, list, func(text, path string) ([]snapshotLabel, error) {
			hits, e := s.SearchEntries(text, survey.SearchOptions{Limit: 10, FilePath: path})
			labels := make([]snapshotLabel, len(hits))
			for i, r := range hits {
				labels[i] = row(r.Entry)
			}
			return labels, e
		})
	})
}

type snapshotLabel struct{ primary, title, path, analyzer string }

func checkStructuredSnapshot(t *testing.T, list func(string, string, int) ([]snapshotLabel, error), search func(string, string) ([]snapshotLabel, error)) {
	rows, err := list("", "", -1)
	if err != nil || len(rows) == 0 {
		t.Fatal("no searchable records")
	}
	type probe struct{ mode, text, path, analyzer string }
	unique := map[probe]bool{}
	for _, row := range rows {
		if row.analyzer != "" {
			unique[probe{mode: "analyzer", analyzer: row.analyzer}] = true
		}
		if len(row.primary) > 2 {
			unique[probe{mode: "primary", text: row.primary}] = true
		}
		words := strings.FieldsFunc(strings.ToLower(row.title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
		slices.SortStableFunc(words, func(x, y string) int { return len(y) - len(x) })
		if len(words) > 0 && len(words[0]) >= 3 {
			unique[probe{mode: "word", text: words[0]}] = true
			for _, w := range words[1:] {
				if len(w) >= 3 && w != words[0] {
					unique[probe{mode: "pair", text: words[0] + " " + w}] = true
					break
				}
			}
		}
		if leaf := filepath.Base(row.path); len(leaf) > 3 && strings.Contains(row.path, "/") {
			unique[probe{mode: "path", path: leaf}] = true
			unique[probe{mode: "list", path: leaf}] = true
		}
	}
	for _, mode := range []string{"primary", "word", "pair", "path", "list", "analyzer"} {
		// Seed the same ordering for a given set of distinct query strings
		// across backends, independent of record IDs or traversal order.
		var args []probe
		for p := range unique {
			if p.mode == mode {
				args = append(args, p)
			}
		}
		if len(args) == 0 {
			continue
		}
		hash := func(p probe) [32]byte {
			return sha256.Sum256([]byte(p.mode + " " + p.text + " " + p.path + " " + p.analyzer))
		}
		slices.SortFunc(args, func(x, y probe) int { a, b := hash(x), hash(y); return slices.Compare(a[:], b[:]) })
		args = args[:min(len(args), 100)]
		run := func(arg probe) ([]snapshotLabel, error) {
			if mode == "list" || mode == "analyzer" {
				return list(arg.path, arg.analyzer, 10)
			}
			return search(arg.text, arg.path)
		}
		top, errors := 0, 0
		var mrr float64
		// Count parse failures as misses. Keep them out of latency samples.
		var valid []probe
		for _, arg := range args {
			hits, e := run(arg)
			if e != nil {
				errors++
				continue
			}
			valid = append(valid, arg)
			for rank, h := range hits {
				match := false
				switch mode {
				case "primary":
					match = strings.EqualFold(h.primary, arg.text)
				case "word", "pair":
					first, last, _ := strings.Cut(arg.text, " ")
					title := strings.ToLower(h.title)
					match = strings.Contains(title, first) && strings.Contains(title, last)
				case "analyzer":
					match = h.analyzer == arg.analyzer
				default:
					match = strings.Contains(h.path, arg.path)
				}
				if match {
					if rank == 0 {
						top++
					}
					mrr += 1 / float64(rank+1)
					break
				}
			}
		}
		if len(valid) == 0 {
			t.Fatalf("no successful %s probes", mode)
		}
		var times []time.Duration
		for i := range 5 {
			for j := range valid {
				start := time.Now()
				if _, err := run(valid[(j+17*i)%len(valid)]); err != nil {
					t.Fatal("timed structured search failed")
				}
				times = append(times, time.Since(start))
			}
		}
		slices.Sort(times)
		t.Logf("%s hit@1=%d/%d MRR@10=%.4f errors=%d p50=%v p95=%v", mode, top, len(args), mrr/float64(len(args)), errors, times[len(times)/2], times[len(times)*95/100])
	}
}
