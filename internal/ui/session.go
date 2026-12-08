package ui

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/Jack200062/ArguTUI/v2/config"
	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
	"github.com/Jack200062/ArguTUI/v2/internal/model"
)

// Session is a live connection to one Argo CD instance. It keeps the
// application store current with a list + watch loop and falls back to
// polling when streaming is not available (e.g. behind some proxies).
type Session struct {
	Inst          *config.Instance
	Client        *argocd.Client
	Store         *model.AppStore
	User          string
	ServerVersion string

	refreshRate time.Duration
	mu          sync.Mutex
	state       string
	lastErr     error
	cancel      context.CancelFunc
	resync      chan struct{}
	// OnAuthError is called when the API answers 401.
	OnAuthError func()
}

// NewSession creates a session (not started).
func NewSession(inst *config.Instance, c *argocd.Client, refresh time.Duration) *Session {
	return &Session{Inst: inst, Client: c, Store: model.NewAppStore(), refreshRate: refresh, resync: make(chan struct{}, 1)}
}

// State returns a short human readable connection state.
func (s *Session) State() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.lastErr
}

func (s *Session) setState(st string, err error) {
	s.mu.Lock()
	s.state, s.lastErr = st, err
	s.mu.Unlock()
}

// Start begins the list/watch loop. The first list is synchronous so the
// caller can report errors (e.g. authentication) immediately.
func (s *Session) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	if err := s.list(ctx); err != nil {
		cancel()
		return err
	}
	go s.loadInfo(ctx)
	go s.loop(ctx)
	return nil
}

// Stop ends the loop.
func (s *Session) Stop() {
	if s.cancel != nil {
		s.cancel()
	}
}

// Resync forces a full re-list.
func (s *Session) Resync() {
	select {
	case s.resync <- struct{}{}:
	default:
	}
}

func (s *Session) loadInfo(ctx context.Context) {
	if ui, err := s.Client.UserInfo(ctx); err == nil {
		s.mu.Lock()
		s.User = ui.Username
		s.mu.Unlock()
	}
	if v, err := s.Client.Version(ctx); err == nil {
		s.mu.Lock()
		s.ServerVersion = v
		s.mu.Unlock()
	}
}

// Info returns user and server version.
func (s *Session) Info() (user, version string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.User, s.ServerVersion
}

func (s *Session) list(ctx context.Context) error {
	start := time.Now()
	lst, err := s.Client.ListApplications(ctx, "")
	if err != nil {
		s.setState("error", err)
		if argocd.IsUnauthorized(err) && s.OnAuthError != nil {
			s.OnAuthError()
		}
		return err
	}
	s.Store.Replace(lst)
	slog.Debug("listed applications", "count", len(lst.Items), "took", time.Since(start))
	return nil
}

func (s *Session) loop(ctx context.Context) {
	backoff := time.Second
	watchFailures := 0
	for ctx.Err() == nil {
		wctx, wcancel := context.WithCancel(ctx)
		errc := make(chan error, 1)
		s.setState("watching", nil)
		go func() {
			errc <- s.Client.WatchApplications(wctx, s.Store.ResourceVersion(), "", "", func(ev argocd.ApplicationWatchEvent) {
				s.Store.Apply(ev)
			})
		}()
		var err error
		connected := time.Now()
		select {
		case err = <-errc:
		case <-s.resync:
			wcancel()
			<-errc
			err = nil
		case <-ctx.Done():
			wcancel()
			return
		}
		wcancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("watch ended", "err", err)
			if time.Since(connected) < 5*time.Second {
				watchFailures++
			} else {
				watchFailures = 0
			}
			if argocd.IsUnauthorized(err) {
				s.setState("unauthorized", err)
				if s.OnAuthError != nil {
					s.OnAuthError()
				}
				return
			}
		}
		if watchFailures >= 3 {
			// Streaming unusable: poll instead.
			s.setState("polling", err)
			s.poll(ctx)
			watchFailures = 0
			continue
		}
		wait := backoff
		if err == nil {
			wait = 0
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
		if err != nil && backoff < 30*time.Second {
			backoff *= 2
		} else if err == nil {
			backoff = time.Second
		}
		// Re-list to catch up with changes missed while disconnected.
		if lerr := s.list(ctx); lerr != nil {
			slog.Warn("re-list failed", "err", lerr)
		}
	}
}

// poll re-lists periodically for a while, then lets the loop try watching again.
func (s *Session) poll(ctx context.Context) {
	t := time.NewTicker(s.refreshRate)
	defer t.Stop()
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		case <-s.resync:
		case <-t.C:
		}
		if err := s.list(ctx); err != nil {
			s.setState("error", err)
		} else {
			s.setState("polling", nil)
		}
	}
}
