package grpcapi

import (
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/store"
)

func TestReviewAcceptanceRPC(t *testing.T) {
	fs, err := store.NewFindingsStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer fs.Close()
	srv := &Server{}
	srv.SetFindingsStore(fs)
	svc := &findingsServiceImpl{server: srv}
	ctx := t.Context()
	in := &FindingAddRequest{Analyzer: "review", Category: "mcp", Severity: "warning", FilePath: "client.go", Line: 1, Title: "Deadline", Detail: "Unbounded request", Metadata: map[string]string{"decision": "timeouts"}}
	res, err := svc.Add(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	id := res.Finding.Id
	if n, err := fs.AcceptFindings([]string{id}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	retry, err := svc.Add(ctx, in)
	if err != nil || retry.Finding.Id != id || !retry.Finding.Accepted {
		t.Fatal(retry, err)
	}
	for _, include := range []bool{false, true} {
		want := 0
		if include {
			want = 1
		}
		list, err := svc.List(ctx, &FindingListRequest{IncludeAccepted: include})
		if err != nil || len(list.Findings) != want {
			t.Fatal(list, err)
		}
		hits, err := svc.Search(ctx, &FindingSearchRequest{Query: "Unbounded", IncludeAccepted: include})
		if err != nil || len(hits.Findings) != want {
			t.Fatal(hits, err)
		}
		stats, err := svc.Stats(ctx, &FindingStatsRequest{IncludeAccepted: include})
		if err != nil || int(stats.Total) != want {
			t.Fatal(stats, err)
		}
		if include && (!list.Findings[0].Accepted || hits.Findings[0].Metadata["decision"] != "timeouts") {
			t.Fatal(list, hits)
		}
	}
}
