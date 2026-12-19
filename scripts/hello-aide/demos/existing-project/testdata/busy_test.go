package grammar

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Exercise the release downloader with its default retry policy, without
// depending on a public service to fail at the right moment.
func TestBusyGrammarServer(t *testing.T) {
	var attempts atomic.Int32
	start := time.Now()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		status := http.StatusServiceUnavailable
		if n == 4 {
			status = http.StatusOK
		}
		t.Logf("request %d at %4d ms   HTTP %d %s", n, time.Since(start).Milliseconds(), status, http.StatusText(status))
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.Write([]byte("fixture"))
		}
	}))
	defer server.Close()
	target := filepath.Join(t.TempDir(), "test.archive")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := downloadToFile(ctx, server.URL+"/grammar", target); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "fixture" || attempts.Load() != 4 {
		t.Fatalf("unexpected result after %d requests: %v", attempts.Load(), err)
	}
}
