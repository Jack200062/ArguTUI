// Package auth implements token, username/password and SSO (OIDC + PKCE)
// login for Argo CD, and caches session tokens in the OS keyring (with a
// 0600 file fallback for headless systems).
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/skratchdot/open-golang/open"
	keyring "github.com/zalando/go-keyring"
	"golang.org/x/oauth2"

	"github.com/Jack200062/ArguTUI/v2/config"
	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
)

const keyringService = "Jack200062.ArgoTUI"

// SSOCallbackPort is fixed: Dex only accepts http://localhost:8085/auth/callback
// for the argo-cd-cli client.
const SSOCallbackPort = 8085

// Session is a cached login.
type Session struct {
	Type         config.LoginType `json:"type"`
	Token        string           `json:"token,omitempty"`
	RefreshToken string           `json:"refresh_token,omitempty"`
}

// Store persists sessions.
type Store interface {
	Get(instance string) (*Session, error)
	Set(instance string, s *Session) error
	Delete(instance string) error
}

// DefaultStore uses the OS keyring and falls back to a file.
func DefaultStore() Store {
	return &fallbackStore{file: &fileStore{path: filepath.Join(stateDir(), "sessions.json")}}
}

func stateDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "argutui")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "argutui")
}

type fallbackStore struct{ file *fileStore }

func (f *fallbackStore) Get(name string) (*Session, error) {
	if raw, err := keyring.Get(keyringService, name); err == nil {
		var s Session
		if err := json.Unmarshal([]byte(raw), &s); err == nil {
			return &s, nil
		}
	}
	return f.file.Get(name)
}

func (f *fallbackStore) Set(name string, s *Session) error {
	b, _ := json.Marshal(s)
	if err := keyring.Set(keyringService, name, string(b)); err == nil {
		return nil
	}
	return f.file.Set(name, s)
}

func (f *fallbackStore) Delete(name string) error {
	_ = keyring.Delete(keyringService, name)
	return f.file.Delete(name)
}

type fileStore struct {
	mu   sync.Mutex
	path string
}

func (f *fileStore) load() map[string]*Session {
	m := map[string]*Session{}
	if b, err := os.ReadFile(f.path); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func (f *fileStore) save(m map[string]*Session) error {
	if err := os.MkdirAll(filepath.Dir(f.path), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(m, "", "  ")
	return os.WriteFile(f.path, b, 0o600)
}

func (f *fileStore) Get(name string) (*Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.load()[name]; ok {
		return s, nil
	}
	return nil, errors.New("no session")
}

func (f *fileStore) Set(name string, s *Session) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.load()
	m[name] = s
	return f.save(m)
}

func (f *fileStore) Delete(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m := f.load()
	delete(m, name)
	return f.save(m)
}

// MemoryStore is an in-memory Store (tests).
type MemoryStore struct {
	mu sync.Mutex
	m  map[string]*Session
}

func (m *MemoryStore) Get(n string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.m[n]; ok {
		return s, nil
	}
	return nil, errors.New("no session")
}

func (m *MemoryStore) Set(n string, s *Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.m == nil {
		m.m = map[string]*Session{}
	}
	m.m[n] = s
	return nil
}

func (m *MemoryStore) Delete(n string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.m, n)
	return nil
}

// Prompter is implemented by the UI to interact with the user.
type Prompter interface {
	// Credentials asks for a username and password. errMsg is non-empty
	// after a failed attempt.
	Credentials(ctx context.Context, instance, username, errMsg string) (user, pass string, err error)
	// SSOStarted is called with the URL the user has to open.
	SSOStarted(instance, url string)
}

// ErrCancelled is returned when the user cancels the login.
var ErrCancelled = errors.New("login cancelled")

// Authenticator obtains tokens for an instance.
type Authenticator struct {
	Instance *config.Instance
	Client   *argocd.Client
	Store    Store
	Prompter Prompter
	// OpenBrowser opens a URL; defaults to the system browser.
	OpenBrowser func(string) error
}

// Login returns a valid token, using the cache when possible. force skips the cache.
func (a *Authenticator) Login(ctx context.Context, force bool) (string, error) {
	inst := a.Instance
	if inst.LoginType == config.LOGIN_TYPE_TOKEN || inst.LoginType == "" {
		if inst.Token == "" {
			return "", fmt.Errorf("instance %q has no token configured", inst.Name)
		}
		return inst.Token, nil
	}
	if !force {
		if s, err := a.Store.Get(inst.Name); err == nil && s.Type == inst.LoginType {
			if s.Token != "" && !Expired(s.Token, time.Minute) && a.valid(ctx, s.Token) {
				return s.Token, nil
			}
			if inst.LoginType == config.LOGIN_TYPE_SSO && s.RefreshToken != "" {
				if tok, rt, err := a.refreshSSO(ctx, s.RefreshToken); err == nil {
					_ = a.Store.Set(inst.Name, &Session{Type: inst.LoginType, Token: tok, RefreshToken: rt})
					return tok, nil
				} else {
					slog.Debug("sso refresh failed", "err", err)
				}
			}
		}
	}
	var (
		tok, rt string
		err     error
	)
	switch inst.LoginType {
	case config.LOGIN_TYPE_CREDENTIALS:
		tok, err = a.passwordLogin(ctx)
	case config.LOGIN_TYPE_SSO:
		tok, rt, err = a.ssoLogin(ctx)
	default:
		err = fmt.Errorf("unsupported login type %q", inst.LoginType)
	}
	if err != nil {
		return "", err
	}
	if err := a.Store.Set(inst.Name, &Session{Type: inst.LoginType, Token: tok, RefreshToken: rt}); err != nil {
		slog.Warn("cannot cache session", "err", err)
	}
	return tok, nil
}

// Logout removes the cached session.
func (a *Authenticator) Logout() error { return a.Store.Delete(a.Instance.Name) }

func (a *Authenticator) valid(ctx context.Context, token string) bool {
	old := a.Client.Token()
	a.Client.SetToken(token)
	defer a.Client.SetToken(old)
	ui, err := a.Client.UserInfo(ctx)
	return err == nil && ui.LoggedIn
}

func (a *Authenticator) passwordLogin(ctx context.Context) (string, error) {
	if a.Prompter == nil {
		return "", errors.New("credentials login requires an interactive terminal")
	}
	user, errMsg := a.Instance.Username, ""
	for attempt := 0; attempt < 5; attempt++ {
		u, p, err := a.Prompter.Credentials(ctx, a.Instance.Name, user, errMsg)
		if err != nil {
			return "", err
		}
		user = u
		tok, err := a.Client.CreateSession(ctx, u, p)
		if err == nil {
			return tok, nil
		}
		if !argocd.IsUnauthorized(err) {
			errMsg = err.Error()
		} else {
			errMsg = "Invalid username or password"
		}
	}
	return "", errors.New("too many failed login attempts")
}

// Expired reports whether a JWT expires within skew. Non-JWT tokens never expire.
func Expired(token string, skew time.Duration) bool {
	exp := JWTExpiry(token)
	return !exp.IsZero() && time.Now().Add(skew).After(exp)
}

// JWTExpiry extracts the exp claim without verifying the signature.
func JWTExpiry(token string) time.Time {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}
	}
	var c struct {
		Exp float64 `json:"exp"`
	}
	if json.Unmarshal(b, &c) != nil || c.Exp == 0 {
		return time.Time{}
	}
	return time.Unix(int64(c.Exp), 0)
}

// ---- SSO -------------------------------------------------------------------

func (a *Authenticator) oauthConfig(ctx context.Context) (*oauth2.Config, *argocd.OIDCConfig, error) {
	st, err := a.Client.Settings(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("get settings: %w", err)
	}
	var issuer, clientID string
	scopes := []string{"openid", "profile", "email", "groups"}
	oc := st.OIDCConfig
	if oc != nil && oc.Issuer != "" {
		issuer = oc.Issuer
		clientID = oc.CLIClientID
		if clientID == "" {
			clientID = oc.ClientID
		}
		if len(oc.Scopes) > 0 {
			scopes = append([]string{"openid"}, oc.Scopes...)
		}
	} else if st.DexConfig != nil && len(st.DexConfig.Connectors) > 0 {
		base := strings.TrimSuffix(a.Client.BaseURL(), "/")
		issuer = base + "/api/dex"
		clientID = "argo-cd-cli"
		oc = &argocd.OIDCConfig{}
	} else {
		return nil, nil, errors.New("SSO is not configured on this Argo CD server")
	}
	scopes = append(scopes, oidc.ScopeOfflineAccess)
	pctx := oidc.ClientContext(ctx, a.Client.HTTPClient())
	provider, err := oidc.NewProvider(pctx, issuer)
	if err != nil {
		return nil, nil, fmt.Errorf("oidc discovery %s: %w", issuer, err)
	}
	return &oauth2.Config{
		ClientID:    clientID,
		Endpoint:    provider.Endpoint(),
		Scopes:      dedupe(scopes),
		RedirectURL: fmt.Sprintf("http://localhost:%d/auth/callback", SSOCallbackPort),
	}, oc, nil
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func randString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)[:n]
}

func (a *Authenticator) ssoLogin(ctx context.Context) (string, string, error) {
	conf, oc, err := a.oauthConfig(ctx)
	if err != nil {
		return "", "", err
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", SSOCallbackPort))
	if err != nil {
		return "", "", fmt.Errorf("cannot listen on localhost:%d for the SSO callback: %w", SSOCallbackPort, err)
	}
	defer ln.Close()
	state := randString(24)
	verifier := randString(43) + randString(20)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	opts := []oauth2.AuthCodeOption{
		oauth2.AccessTypeOffline,
		oauth2.SetAuthURLParam("code_challenge", challenge),
		oauth2.SetAuthURLParam("code_challenge_method", "S256"),
	}
	if len(oc.IDTokenClaims) > 0 {
		if b, err := json.Marshal(map[string]interface{}{"id_token": oc.IDTokenClaims}); err == nil {
			opts = append(opts, oauth2.SetAuthURLParam("claims", string(b)))
		}
	}
	authURL := conf.AuthCodeURL(state, opts...)

	type result struct {
		tok, rt string
		err     error
	}
	done := make(chan result, 1)
	var once sync.Once
	finish := func(r result) { once.Do(func() { done <- r }) }
	xctx := oidc.ClientContext(ctx, a.Client.HTTPClient())
	srv := &http.Server{ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/callback" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		if e := q.Get("error"); e != "" {
			msg := e + ": " + q.Get("error_description")
			http.Error(w, msg, http.StatusBadRequest)
			finish(result{err: errors.New(msg)})
			return
		}
		if q.Get("state") != state {
			http.Error(w, "invalid state", http.StatusBadRequest)
			return
		}
		tok, err := conf.Exchange(xctx, q.Get("code"), oauth2.SetAuthURLParam("code_verifier", verifier))
		if err != nil {
			http.Error(w, "token exchange failed", http.StatusBadRequest)
			finish(result{err: fmt.Errorf("token exchange: %w", err)})
			return
		}
		idt, _ := tok.Extra("id_token").(string)
		if idt == "" {
			finish(result{err: errors.New("no id_token in token response")})
			http.Error(w, "no id_token", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><body style="font-family:sans-serif;text-align:center;margin-top:15%"><h2>ArguTUI: authentication successful</h2><p>You can close this window and return to the terminal.</p><script>window.close()</script></body></html>`))
		finish(result{tok: idt, rt: tok.RefreshToken})
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	if a.Prompter != nil {
		a.Prompter.SSOStarted(a.Instance.Name, authURL)
	}
	openFn := a.OpenBrowser
	if openFn == nil {
		openFn = open.Start
	}
	if err := openFn(authURL); err != nil {
		slog.Warn("cannot open browser", "err", err)
	}
	tctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	select {
	case r := <-done:
		return r.tok, r.rt, r.err
	case <-tctx.Done():
		if errors.Is(ctx.Err(), context.Canceled) {
			return "", "", ErrCancelled
		}
		return "", "", errors.New("SSO login timed out")
	}
}

func (a *Authenticator) refreshSSO(ctx context.Context, refresh string) (string, string, error) {
	conf, _, err := a.oauthConfig(ctx)
	if err != nil {
		return "", "", err
	}
	tok, err := conf.TokenSource(oidc.ClientContext(ctx, a.Client.HTTPClient()), &oauth2.Token{RefreshToken: refresh}).Token()
	if err != nil {
		return "", "", err
	}
	idt, _ := tok.Extra("id_token").(string)
	if idt == "" {
		return "", "", errors.New("no id_token in refresh response")
	}
	rt := tok.RefreshToken
	if rt == "" {
		rt = refresh
	}
	return idt, rt, nil
}
