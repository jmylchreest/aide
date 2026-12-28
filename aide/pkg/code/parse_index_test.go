package code

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseForIndexParity(t *testing.T) {
	p := newTestParser()
	defer p.Close()
	for _, tc := range []struct{ lang, source string }{
		{"go", "package p\n// Call invokes helper.\nfunc Call(){ helper() }"},
		{"c", "int example(void) { return helper(); }"},
		{"go", "package broken\nfunc partial( { doIt()"},
		{"go", ""}, {"unsupported", "anything"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			b := []byte(tc.source)
			syms, err := p.ParseContent(b, tc.lang, "example")
			if err != nil {
				t.Fatal(err)
			}
			refs, err := p.ParseContentReferences(b, tc.lang, "example")
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(tc.source, "Call invokes") && (len(syms) == 0 || len(refs) == 0) {
				t.Fatal("expected both definitions and references")
			}
			gotS, gotR, err := p.ParseForIndex(b, tc.lang, "example")
			if err != nil {
				t.Fatal(err)
			}
			for _, list := range [][]*Symbol{syms, gotS} {
				for _, s := range list {
					s.ID = ""
					s.CreatedAt = time.Time{}
				}
			}
			for _, list := range [][]*Reference{refs, gotR} {
				for _, r := range list {
					r.ID = ""
					r.CreatedAt = time.Time{}
				}
			}
			if !reflect.DeepEqual(syms, gotS) || !reflect.DeepEqual(refs, gotR) {
				t.Fatalf("combined output differs for %q", tc.source)
			}
		})
	}
}

func BenchmarkIndexExtraction(b *testing.B) {
	p := newTestParser()
	defer p.Close()
	data := []byte("package p\n" + strings.Repeat("func Call(){ helper() }\n", 128))
	for _, mode := range []string{"separate", "shared"} {
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var s []*Symbol
				var r []*Reference
				var err error
				if mode == "separate" {
					s, err = p.ParseContent(data, "go", "example.go")
					if err == nil {
						r, err = p.ParseContentReferences(data, "go", "example.go")
					}
				} else {
					s, r, err = p.ParseForIndex(data, "go", "example.go")
				}
				if err != nil || len(s) == 0 || len(r) == 0 {
					b.Fatalf("missing extraction: %v", err)
				}
			}
		})
	}
}
