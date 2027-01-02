package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
)

// TestKernelRelevance checks a dedicated Linux 7.4 benchmark checkout.
// Set AIDE_BENCH_KERNEL to its source root and AIDE_BENCH_CODE_DIR to
// .aide/memory/checkouts/<id>/code under that root. Opening an index can
// migrate it. Use a disposable benchmark checkout built by this binary.
//
// The fixture combines named navigation targets with seeded samples from
// ten C files and two headers. Compare path, first line and spelling. The
// generated IDs and backend-specific scores differ across clean builds.
func TestKernelRelevance(t *testing.T) {
	root := os.Getenv("AIDE_BENCH_KERNEL")
	if root == "" {
		t.Skip("set AIDE_BENCH_KERNEL for Linux 7.4 search checks")
	}
	dir := os.Getenv("AIDE_BENCH_CODE_DIR")
	db := filepath.Join(dir, "index.db")
	if _, err := os.Stat(db); dir == "" || err != nil {
		t.Fatalf("expected a populated AIDE_BENCH_CODE_DIR, got %q", dir)
	}
	cs, err := NewCodeStore(db, filepath.Join(dir, "search.bleve"))
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	fixture, err := os.ReadFile("testdata/linux-7.4-symbols.tsv")
	if err != nil {
		t.Fatal(err)
	}
	rank := func(q string, opts code.SearchOptions, file string, line int, name string) int {
		t.Helper()
		opts.Limit = 20
		hits, err := cs.SearchSymbols("*"+q+"*", opts)
		if err != nil {
			t.Fatal(err)
		}
		for i, h := range hits[:min(len(hits), opts.Limit)] {
			s := h.Symbol
			if filepath.ToSlash(s.FilePath) == file && s.StartLine == line && s.Name == name {
				return i + 1
			}
		}
		return 0
	}
	var first, five, twenty, total int
	var reciprocal float64
	for _, row := range strings.Split(strings.TrimSpace(string(fixture)), "\n") {
		var file, name string
		var line int
		if _, err := fmt.Sscan(row, &file, &line, &name); err != nil {
			t.Fatal(err)
		}
		src, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(string(src), "\n")
		// A return type can occupy the line above the function name.
		if line < 1 || line > len(lines) || !strings.Contains(strings.Join(lines[line-1:min(line+1, len(lines))], " "), name) {
			t.Fatalf("source mismatch %s", row)
		}
		total++
		r := rank(name, code.SearchOptions{}, file, line, name)
		if r == 0 {
			syms, err := cs.GetFileSymbols(filepath.FromSlash(file))
			if err != nil {
				t.Fatal(err)
			}
			indexed := false
			for _, s := range syms {
				if s.Name == name && s.StartLine == line {
					indexed = true
					break
				}
			}
			t.Logf("miss %s indexed=%t", row, indexed)
			if name != "kernel_wait" && name != "net_device" {
				t.Errorf("unexpected miss %s", row)
			}
			continue
		}
		twenty++
		if r <= 5 {
			five++
		}
		if r == 1 {
			first++
		}
		reciprocal += 1 / float64(r)
	}
	t.Logf("targets=%d top1=%d top5=%d top20=%d MRR@20=%.4f", total, first, five, twenty, reciprocal/float64(total))
	if total != 71 || first < 67 || five < 69 || twenty < 69 {
		t.Error("below Linux 7.4 baseline")
	}
	for _, tc := range []struct {
		q, file, name string
		line          int
		opts          code.SearchOptions
	}{
		{"tcp_v4_rc", "net/ipv4/tcp_ipv4.c", "tcp_v4_rcv", 2118, code.SearchOptions{Kind: code.KindFunction}},
		{"copy_to_user", "include/linux/uaccess.h", "copy_to_user", 225, code.SearchOptions{Language: "c", FilePath: "uaccess.h"}},
		{"net_device", "include/linux/netdevice.h", "net_device", 2169, code.SearchOptions{FilePath: "netdevice.h"}},
	} {
		r := rank(tc.q, tc.opts, tc.file, tc.line, tc.name)
		t.Logf("filtered %s rank=%d", tc.q, r)
		if r == 0 && tc.name != "net_device" {
			t.Errorf("filtered target missing %s", tc.name)
		}
	}
	hits, err := cs.SearchSymbols("*aide_no_such_kernel_symbol_42*", code.SearchOptions{})
	if err != nil || len(hits) != 0 {
		t.Errorf("absent query returned %d hits, err=%v", len(hits), err)
	}
}
