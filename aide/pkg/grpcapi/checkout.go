package grpcapi

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/anchor"
	"github.com/jmylchreest/aide/aide/pkg/checkout"
	"github.com/jmylchreest/aide/aide/pkg/codeindex"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const checkoutRootKey = "aide-checkout-root"

func (s *Server) SeedSource() codeindex.Seed { return s.seedFile }

// AcquireCheckout lets an in-process MCP session use the same routing and
// ownership checks as a gRPC client. Release must cover the complete tool call.
func (s *Server) AcquireCheckout(ctx context.Context, root string) (*Server, func(), error) {
	return s.checkoutFor(metadata.NewIncomingContext(ctx, metadata.Pairs(checkoutRootKey, root)))
}

// AcquireStoredFindingsCheckout does not wait for the code store to open or
// reconcile. The caller must only read stored findings.
func (s *Server) AcquireStoredFindingsCheckout(ctx context.Context, root string) (*Server, func(), error) {
	return s.routeCheckout(metadata.NewIncomingContext(ctx, metadata.Pairs(checkoutRootKey, root)), false)
}

type checkoutOwner struct {
	server  *Server
	startup *checkoutStartup
	stop    func()
}

// Stored surveys and findings are usable during code startup. Code-dependent
// requests share an attempt and can retry after a failure.
type checkoutStartup struct {
	mu      sync.Mutex
	open    func() (func(), error)
	current *checkoutAttempt
}

type checkoutAttempt struct {
	done chan struct{}
	stop func()
	err  error
}

func (s *checkoutStartup) start() *checkoutAttempt {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.current; a != nil {
		select {
		case <-a.done:
			if a.err == nil {
				return a
			}
		default:
			return a
		}
	}
	a := &checkoutAttempt{done: make(chan struct{})}
	s.current = a
	go func() {
		a.stop, a.err = s.open()
		close(a.done)
	}()
	return a
}

func (a *checkoutAttempt) wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-a.done:
		return a.err
	}
}

// The manager holds its exclusive lock, so no new attempt can start.
func (s *checkoutStartup) close() {
	if a := s.current; a != nil {
		<-a.done
		if a.stop != nil {
			a.stop()
		}
	}
}

// One manager belongs to the elected memory database owner. Its read lock is
// held for the lifetime of each checkout RPC, including streaming requests.
type checkoutManager struct {
	mu     sync.RWMutex
	owners map[string]checkoutOwner
	onOpen func(*Server, checkout.Info) (func(), error)
	closed bool
}

func (s *Server) SourceRoot() string {
	if s.checkoutInfo != nil {
		return s.checkoutInfo.Root
	}
	return store.ProjectRootFromDB(s.dbPath)
}

// EnableCheckouts registers this process's existing stores and enables lazy
// ownership of other worktrees of the same repository. Called before Start.
func (s *Server) EnableCheckouts(root string, onOpen func(*Server, checkout.Info) (func(), error)) error {
	c, err := store.CheckoutInfo(s.dbPath, root)
	if err != nil {
		return err
	}
	if err := store.RegisterCheckout(s.dbPath, c); err != nil {
		return err
	}
	s.checkoutInfo = &c
	s.checkouts = &checkoutManager{owners: map[string]checkoutOwner{c.ID: {server: s}}, onOpen: onOpen}
	return nil
}

func (s *Server) checkoutFor(ctx context.Context) (*Server, func(), error) {
	return s.routeCheckout(ctx, true)
}

func (s *Server) routeCheckout(ctx context.Context, waitForIndex bool) (*Server, func(), error) {
	m := s.checkouts
	if m == nil {
		return s, func() {}, nil
	}
	root := store.ProjectRootFromDB(s.dbPath)
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if values := md.Get(checkoutRootKey); len(values) > 0 {
			root = values[0]
		}
	}
	if !filepath.IsAbs(root) {
		return nil, nil, status.Error(codes.InvalidArgument, "checkout root must be absolute")
	}
	c, err := store.CheckoutInfo(s.dbPath, root)
	if err != nil {
		return nil, nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if c.Root != anchor.RealPath(root) {
		return nil, nil, status.Error(codes.InvalidArgument, "checkout root no longer identifies that checkout")
	}
	m.mu.RLock()
	if owner, ok := m.owners[c.ID]; ok && !m.closed {
		if owner.server.SourceRoot() == c.Root {
			if owner.startup == nil {
				return owner.server, m.mu.RUnlock, nil
			}
			attempt := owner.startup.start()
			if !waitForIndex {
				return owner.server, m.mu.RUnlock, nil
			}
			select {
			case <-attempt.done:
				if attempt.err == nil {
					return owner.server, m.mu.RUnlock, nil
				}
			default:
			}
			// Wait without pinning other checkouts. Revalidate the owner
			// after startup in case it moved or was closed in the meantime.
			m.mu.RUnlock()
			if err := attempt.wait(ctx); err != nil {
				return nil, nil, fmt.Errorf("open checkout %s: %w", c.ID, err)
			}
			return s.routeCheckout(ctx, waitForIndex)
		}
		if owner.server == s {
			m.mu.RUnlock()
			return nil, nil, status.Error(codes.FailedPrecondition, "daemon checkout moved; restart the daemon to reopen its watcher")
		}
	}
	m.mu.RUnlock()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, nil, status.Error(codes.Unavailable, "checkout stores are closed")
	}
	if owner, ok := m.owners[c.ID]; ok && owner.server.SourceRoot() != c.Root {
		if owner.stop != nil {
			owner.stop()
		}
		delete(m.owners, c.ID)
	}
	if _, ok := m.owners[c.ID]; !ok {
		owner, err := s.openCheckout(c)
		if err != nil {
			m.mu.Unlock()
			return nil, nil, err
		}
		m.owners[c.ID] = owner
	}
	m.mu.Unlock()
	// Reacquire through the lookup so shutdown cannot race the returned handle.
	return s.routeCheckout(ctx, waitForIndex)
}

func (s *Server) openCheckout(c checkout.Info) (checkoutOwner, error) {
	if err := store.RegisterCheckout(s.dbPath, c); err != nil {
		return checkoutOwner{}, err
	}
	dir := store.CheckoutDir(s.dbPath, c)
	location := store.CheckoutCode(dir)
	fs, err := store.NewCheckoutFindingsStore(filepath.Join(dir, "findings"), s.store, c)
	if err != nil {
		return checkoutOwner{}, err
	}
	ss, err := store.NewSurveyStore(filepath.Join(dir, "survey"))
	if err != nil {
		fs.Close()
		return checkoutOwner{}, err
	}
	scoped := NewServer(s.store, s.dbPath, "", s.grammarLoader)
	scoped.Diagnostics = s.Diagnostics
	scoped.checkoutInfo = &c
	scoped.SetFindingsStore(fs)
	scoped.SetSurveyStore(ss)
	// Existing stores are independent; only verified record bundles are copied.
	for _, owner := range s.checkouts.owners {
		if source, ok := owner.server.GetCodeStore().(*store.CodeStore); ok {
			scoped.seedFile = source.SeedFile
			break
		}
	}
	// Opening can wait for the database lock or rebuild the search index.
	// Share that work with reconciliation, reusing the handle if only the
	// reconciliation needs to retry.
	onOpen := s.checkouts.onOpen
	startup := &checkoutStartup{open: func() (func(), error) {
		if scoped.GetCodeStore() == nil {
			cs, err := location.Open()
			if err != nil {
				return nil, err
			}
			scoped.SetCodeStore(cs)
		}
		if onOpen != nil {
			return onOpen(scoped, c)
		}
		return nil, nil
	}}
	return checkoutOwner{server: scoped, startup: startup, stop: func() {
		startup.close()
		ss.Close()
		fs.Close()
		if cs := scoped.GetCodeStore(); cs != nil {
			cs.Close()
		}
	}}, nil
}

func (s *Server) closeCheckouts() {
	if m := s.checkouts; m != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.closed {
			return
		}
		m.closed = true
		for _, o := range m.owners {
			if o.stop != nil {
				o.stop()
			}
		}
	}
}

// CheckSearchIndexes visits only stores the daemon already owns. Hold the
// checkout read lock just as an RPC would, so pruning cannot close a store
// during a repair. Never open an idle checkout for housekeeping.
func (s *Server) CheckSearchIndexes(ctx context.Context) error {
	m := s.checkouts
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		return nil
	}
	var errs []error
	if mem, ok := s.store.(interface{ CheckMemorySearch(context.Context) error }); ok {
		if err := mem.CheckMemorySearch(ctx); err != nil {
			errs = append(errs, fmt.Errorf("memory: %w", err))
		}
	}
	for id, owner := range m.owners {
		srv := owner.server
		for _, candidate := range []any{srv.GetCodeStore(), srv.GetFindingsStore(), srv.GetSurveyStore()} {
			if err := ctx.Err(); err != nil {
				return err
			}
			if checker, ok := candidate.(interface{ CheckSearchIndex() error }); ok {
				if err := checker.CheckSearchIndex(); err != nil {
					errs = append(errs, fmt.Errorf("checkout %s %T: %w", id, candidate, err))
				}
			}
		}
	}
	return errors.Join(errs...)
}

// PruneCheckoutCaches takes the manager's exclusive lock, waiting for all RPCs
// before stopping an orphan's watcher and releasing its store handles.
func (s *Server) PruneCheckoutCaches(now time.Time) (int, error) {
	m := s.checkouts
	if m == nil {
		return 0, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return 0, nil
	}
	pinned := map[string]bool{s.checkoutInfo.ID: true}
	return store.PruneCheckouts(s.dbPath, s.store, now, pinned, func(c checkout.Info) error {
		if owner, ok := m.owners[c.ID]; ok {
			if owner.stop != nil {
				owner.stop()
			}
			delete(m.owners, c.ID)
		}
		return nil
	})
}
