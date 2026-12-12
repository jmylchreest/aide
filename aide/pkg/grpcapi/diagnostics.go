package grpcapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/pprof"
	"os"
	"path/filepath"
	"runtime/trace"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/config"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const stallThreshold = 1500 * time.Millisecond
const maxRetainedTraces = 4

type diagnosticsSession struct {
	listener       net.Listener
	server         *http.Server
	recorder       *trace.FlightRecorder
	url, requested string
	expires        time.Time
	timer          *time.Timer
	nextCapture    time.Time
}

// Diagnostics owns the recorder and listening socket for one daemon.
type Diagnostics struct {
	UnimplementedDiagnosticsServiceServer
	dir       string
	mu        sync.Mutex
	active    atomic.Pointer[diagnosticsSession]
	lastTrace string
}

func (d *Diagnostics) URL() string {
	if d != nil {
		if s := d.active.Load(); s != nil {
			return s.url
		}
	}
	return ""
}

func (d *Diagnostics) Control(ctx context.Context, req *DiagnosticsRequest) (*DiagnosticsResponse, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	if req.Action != "start" && (req.Address != "" || req.DurationNs != 0) {
		return nil, status.Error(codes.InvalidArgument, "address and duration apply only to start")
	}
	switch req.Action {
	case "start":
		if err := d.start(req); err != nil {
			return nil, err
		}
	case "stop":
		d.stop()
	case "status":
	case "snapshot":
		s := d.active.Load()
		if s == nil {
			return nil, status.Error(codes.FailedPrecondition, "diagnostics are disarmed")
		}
		if err := d.snapshot(s, "manual"); err != nil {
			return nil, err
		}
	default:
		return nil, status.Error(codes.InvalidArgument, "unknown diagnostics action")
	}
	resp := &DiagnosticsResponse{Pid: int64(os.Getpid()), LastTrace: d.lastTrace}
	if s := d.active.Load(); s != nil {
		resp.Armed = true
		resp.PprofUrl = s.url
		if !s.expires.IsZero() {
			resp.ExpiresAt = s.expires.UTC().Format(time.RFC3339Nano)
		}
	}
	return resp, nil
}

func (d *Diagnostics) start(req *DiagnosticsRequest) error {
	if req.DurationNs < 0 {
		return status.Error(codes.InvalidArgument, "duration must be positive")
	}
	if s := d.active.Load(); s != nil {
		if req.Address != "" && req.Address != s.requested && "http://"+req.Address+"/debug/pprof/" != s.url {
			return status.Error(codes.AlreadyExists, "already armed on "+s.url)
		}
		return nil
	}
	addr := req.Address
	if addr == "" {
		addr = config.Get().Diagnostics.Addr
	}
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return status.Error(codes.InvalidArgument, "expected loopback host:port")
	}
	if host == "localhost" {
		host = "127.0.0.1"
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return status.Error(codes.InvalidArgument, "diagnostics requires a loopback IP")
	}
	if _, err = strconv.ParseUint(port, 10, 16); err != nil {
		return status.Error(codes.InvalidArgument, "invalid port")
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return fmt.Errorf("bind diagnostics: %w", err)
	}
	fr := trace.NewFlightRecorder(trace.FlightRecorderConfig{MinAge: 5 * time.Second, MaxBytes: 8 << 20})
	if err = fr.Start(); err != nil {
		ln.Close()
		return fmt.Errorf("start flight recorder: %w", err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
	s := &diagnosticsSession{
		listener:  ln,
		recorder:  fr,
		server:    &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute},
		url:       "http://" + ln.Addr().String() + "/debug/pprof/",
		requested: addr,
	}
	d.active.Store(s)
	if req.DurationNs > 0 {
		duration := time.Duration(req.DurationNs)
		s.expires = time.Now().Add(duration)
		s.timer = time.AfterFunc(duration, func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.active.Load() == s {
				d.stop()
			}
		})
	}
	go func() {
		if err := s.server.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("diagnostics HTTP: %v", err)
		}
	}()
	return nil
}

func (d *Diagnostics) stop() {
	if s := d.active.Swap(nil); s != nil {
		if s.timer != nil {
			s.timer.Stop()
		}
		s.server.Close()
		s.listener.Close() // Also release a listener stopped before Serve starts.
		s.recorder.Stop()
	}
}

func (d *Diagnostics) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stop()
}

// Watch triggers on a still-pending operation, even if its caller times out.
func (d *Diagnostics) Watch(operation string) func() {
	s := d.active.Load()
	if s == nil {
		return func() {}
	}
	t := time.AfterFunc(stallThreshold, func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.active.Load() != s || time.Now().Before(s.nextCapture) {
			return
		}
		s.nextCapture = time.Now().Add(time.Minute)
		if err := d.snapshot(s, operation); err != nil {
			log.Printf("diagnostics snapshot: %v", err)
		}
	})
	return func() { t.Stop() }
}

func (d *Diagnostics) intercept(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	if !strings.HasPrefix(info.FullMethod, "/aidememory.DiagnosticsService/") {
		defer d.Watch(info.FullMethod)()
	}
	return handler(ctx, req)
}

// Trace files are private, atomically published, and retained across sessions.
func (d *Diagnostics) snapshot(s *diagnosticsSession, operation string) error {
	if err := os.MkdirAll(d.dir, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(d.dir)
	if err != nil {
		return err
	}
	// ReadDir sorts by name; the UTC timestamp sorts chronologically.
	var paths []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() {
			continue
		}
		// Snapshots are serialized by the owning daemon, so existing partials
		// were abandoned before this capture began.
		if strings.HasPrefix(name, ".capture-") {
			if err := os.Remove(filepath.Join(d.dir, name)); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(name, "stall-") && strings.HasSuffix(name, ".trace") {
			paths = append(paths, filepath.Join(d.dir, name))
		}
	}
	f, err := os.CreateTemp(d.dir, ".capture-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	// MaxBytes is a runtime hint. Enforce the on-disk limit independently.
	writer := &traceWriter{w: f, remaining: 32 << 20}
	_, writeErr := s.recorder.WriteTo(writer)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	name := "stall-" + time.Now().UTC().Format("20060102T150405.000000000") + "-" + strings.ReplaceAll(strings.Trim(operation, "/"), "/", "-") + ".trace"
	target := filepath.Join(d.dir, name)
	if err := publishTrace(f.Name(), target, paths); err != nil {
		return err
	}
	d.lastTrace = target
	log.Printf("diagnostics capture operation=%s trace=%s", operation, name)
	return nil
}

// previous is sorted oldest first. Preserve the last four good captures if
// publication fails, including when recovering from an interrupted rotation.
func publishTrace(temp, target string, previous []string) error {
	for len(previous) > maxRetainedTraces {
		if err := os.Remove(previous[0]); err != nil {
			return fmt.Errorf("prune excess trace: %w", err)
		}
		previous = previous[1:]
	}
	if err := os.Rename(temp, target); err != nil {
		return err
	}
	if len(previous) == maxRetainedTraces {
		if err := os.Remove(previous[0]); err != nil {
			// If rollback also fails, the next attempt must clear the excess
			// above before it can publish another trace.
			return errors.Join(fmt.Errorf("rotate oldest trace: %w", err), os.Remove(target))
		}
	}
	return nil
}

type traceWriter struct {
	w         io.Writer
	remaining int64
}

func (w *traceWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > w.remaining {
		return 0, fmt.Errorf("diagnostics trace exceeds disk budget")
	}
	n, err := w.w.Write(p)
	w.remaining -= int64(n)
	return n, err
}
