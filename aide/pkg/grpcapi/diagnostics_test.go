package grpcapi

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDiagnosticsLifecycle(t *testing.T) {
	d := &Diagnostics{dir: t.TempDir()}
	defer d.Close()
	control := func(action string) *DiagnosticsResponse {
		t.Helper()
		r, err := d.Control(context.Background(), &DiagnosticsRequest{Action: action})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	for _, addr := range []string{ln.Addr().String(), "0.0.0.0:0"} {
		if _, err = d.Control(context.Background(), &DiagnosticsRequest{Action: "start", Address: addr}); err == nil || control("status").Armed {
			t.Fatalf("failed start must roll back for %s", addr)
		}
	}
	enabled := control("start")
	if !enabled.Armed || control("start").PprofUrl != enabled.PprofUrl {
		t.Fatal("start must be idempotent")
	}
	r, err := http.Get(enabled.PprofUrl + "goroutine")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatal(r.Status)
	}
	end := d.Watch("test-stall")
	defer end()
	deadline := time.Now().Add(5 * time.Second)
	var path string
	for time.Now().Before(deadline) {
		path = control("status").LastTrace
		if path != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.HasPrefix(string(data), "go 1.") {
		t.Fatalf("invalid saved trace: %v", err)
	}
	if control("stop").Armed || control("stop").PprofUrl != "" {
		t.Fatal("stop must be idempotent")
	}
	if r, err := http.Get(enabled.PprofUrl); err == nil {
		r.Body.Close()
		t.Fatal("listener survived stop")
	}
	_, err = d.Control(context.Background(), &DiagnosticsRequest{Action: "start", DurationNs: int64(50 * time.Millisecond)})
	if err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for control("status").Armed && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if control("status").Armed {
		t.Fatal("session did not expire")
	}
}

func BenchmarkDisarmedDiagnosticsWatch(b *testing.B) {
	d := &Diagnostics{}
	b.ReportAllocs()
	for b.Loop() {
		d.Watch("test")()
	}
}

func TestDiagnosticsExpiredQueuedStart(t *testing.T) {
	d := &Diagnostics{dir: t.TempDir()}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	d.mu.Lock()
	result := make(chan error, 1)
	go func() {
		_, err := d.Control(ctx, &DiagnosticsRequest{Action: "start"})
		result <- err
	}()
	<-ctx.Done()
	d.mu.Unlock()
	if err := <-result; status.Code(err) != codes.DeadlineExceeded || d.URL() != "" {
		t.Fatalf("expired start: err=%v url=%q", err, d.URL())
	}
}

func TestDiagnosticsRecoverInterruptedCapture(t *testing.T) {
	d := &Diagnostics{dir: t.TempDir()}
	defer d.Close()
	partial, err := os.CreateTemp(d.dir, ".capture-*")
	if err != nil {
		t.Fatal(err)
	}
	if err := partial.Close(); err != nil {
		t.Fatal(err)
	}
	previous := filepath.Join(d.dir, "stall-previous.trace")
	if err := os.WriteFile(previous, []byte("previous capture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"start", "snapshot"} {
		if _, err := d.Control(context.Background(), &DiagnosticsRequest{Action: action}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(partial.Name()); !os.IsNotExist(err) {
		t.Fatalf("stale partial: %v", err)
	}
	if _, err := os.Stat(previous); err != nil {
		t.Fatal(err)
	}
}
