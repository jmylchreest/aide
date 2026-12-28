package main

import (
	"path/filepath"
	"testing"
)

func TestCompleteToolCLI(t *testing.T) {
	for _, mode := range []string{"direct", "daemon"} {
		t.Run(mode, func(t *testing.T) {
			db := filepath.Join(t.TempDir(), "memory.db")
			if mode == "daemon" {
				db = startDaemonForTest(t)
			}
			if err := cmdState(db, []string{"complete-tool", "Read", "--session=s", "--agent=a"}); err != nil {
				t.Fatal(err)
			}
			b, err := NewBackend(db)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			if b.UsingGRPC() != (mode == "daemon") {
				t.Fatalf("unexpected backend for %s", mode)
			}
			for _, scope := range []string{"s", "a"} {
				got, err := b.GetState("toolCalls", scope)
				if err != nil || got == nil || got.Value != "1" {
					t.Fatalf("scope %s: %+v, %v", scope, got, err)
				}
			}
		})
	}
}
