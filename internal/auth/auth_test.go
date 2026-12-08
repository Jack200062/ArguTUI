package auth

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Jack200062/ArguTUI/v2/config"
	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
	"github.com/Jack200062/ArguTUI/v2/internal/fake"
)

type stubPrompter struct {
	answers [][2]string
	calls   int
	errs    []string
}

func (p *stubPrompter) Credentials(_ context.Context, _, _, errMsg string) (string, string, error) {
	p.errs = append(p.errs, errMsg)
	if p.calls >= len(p.answers) {
		return "", "", ErrCancelled
	}
	a := p.answers[p.calls]
	p.calls++
	return a[0], a[1], nil
}
func (p *stubPrompter) SSOStarted(string, string) {}

func jwt(exp time.Time) string {
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, exp.Unix())))
	return "e30." + payload + ".sig"
}

func TestJWTExpiry(t *testing.T) {
	if !Expired(jwt(time.Now().Add(-time.Hour)), 0) {
		t.Error("expired token not detected")
	}
	if Expired(jwt(time.Now().Add(time.Hour)), time.Minute) {
		t.Error("valid token reported expired")
	}
	if Expired("opaque-token", 0) {
		t.Error("opaque tokens never expire")
	}
}

func TestTokenLogin(t *testing.T) {
	a := &Authenticator{Instance: &config.Instance{Name: "x", LoginType: config.LOGIN_TYPE_TOKEN, Token: "abc"}}
	if tok, err := a.Login(context.Background(), false); err != nil || tok != "abc" {
		t.Fatal(tok, err)
	}
	a.Instance.Token = ""
	if _, err := a.Login(context.Background(), false); err == nil {
		t.Fatal("expected error for missing token")
	}
}

func TestCredentialsLoginRetryAndCache(t *testing.T) {
	fs := fake.New(fake.Config{Apps: 1, Username: "admin", Password: "pw"})
	srv := httptest.NewServer(fs)
	defer srv.Close()
	c, _ := argocd.New(argocd.Options{Server: srv.URL})
	store := &MemoryStore{}
	p := &stubPrompter{answers: [][2]string{{"admin", "bad"}, {"admin", "pw"}}}
	inst := &config.Instance{Name: "fake", LoginType: config.LOGIN_TYPE_CREDENTIALS, Username: "admin"}
	a := &Authenticator{Instance: inst, Client: c, Store: store, Prompter: p}
	tok, err := a.Login(context.Background(), false)
	if err != nil || tok == "" {
		t.Fatal(err)
	}
	if p.calls != 2 || p.errs[1] != "Invalid username or password" {
		t.Errorf("prompts=%d errs=%v", p.calls, p.errs)
	}
	// Second login uses the cached session without prompting.
	tok2, err := a.Login(context.Background(), false)
	if err != nil || tok2 != tok || p.calls != 2 {
		t.Errorf("cache not used: %v calls=%d", err, p.calls)
	}
	// Cancel.
	_ = a.Logout()
	if _, err := a.Login(context.Background(), false); err != ErrCancelled {
		t.Errorf("want cancel, got %v", err)
	}
}

func TestFileStore(t *testing.T) {
	fsr := &fileStore{path: t.TempDir() + "/s.json"}
	if _, err := fsr.Get("a"); err == nil {
		t.Fatal("empty store")
	}
	if err := fsr.Set("a", &Session{Token: "t"}); err != nil {
		t.Fatal(err)
	}
	if s, err := fsr.Get("a"); err != nil || s.Token != "t" {
		t.Fatal(s, err)
	}
	_ = fsr.Delete("a")
	if _, err := fsr.Get("a"); err == nil {
		t.Fatal("not deleted")
	}
}
