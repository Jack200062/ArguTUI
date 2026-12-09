package argocd_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
	"github.com/Jack200062/ArguTUI/v2/internal/fake"
)

func newClient(t *testing.T, cfg fake.Config) (*argocd.Client, *fake.Server) {
	t.Helper()
	fs := fake.New(cfg)
	srv := httptest.NewServer(fs)
	t.Cleanup(func() { fs.Close(); srv.Close() })
	c, err := argocd.New(argocd.Options{Server: srv.URL, Token: cfg.Token})
	if err != nil {
		t.Fatal(err)
	}
	return c, fs
}

func TestNormalizeServer(t *testing.T) {
	for in, want := range map[string]string{
		"argocd.example.com":     "https://argocd.example.com",
		"localhost:8080":         "https://localhost:8080",
		"http://localhost:8080/": "http://localhost:8080",
		"https://host/argo-cd/":  "https://host/argo-cd",
	} {
		u, err := argocd.NormalizeServer(in)
		if err != nil || u.String() != want {
			t.Errorf("%s: %v %v", in, u, err)
		}
	}
	if _, err := argocd.NormalizeServer(" "); err == nil {
		t.Error("expected error")
	}
}

func TestClientCRUD(t *testing.T) {
	c, fs := newClient(t, fake.Config{Apps: 20, ResourcesPerApp: 12, Token: "secret"})
	ctx := context.Background()
	lst, err := c.ListApplications(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(lst.Items) != 20 || lst.Metadata.ResourceVersion == "" {
		t.Fatalf("items=%d rv=%q", len(lst.Items), lst.Metadata.ResourceVersion)
	}
	if lst.Items[0].Status.Resources != nil {
		t.Error("list should use the reduced field set")
	}
	app, err := c.GetApplication(ctx, "app-00003", "argocd", "")
	if err != nil || len(app.Status.Resources) == 0 || len(app.Status.History) == 0 {
		t.Fatalf("get: %v %+v", err, app)
	}
	tree, err := c.ResourceTree(ctx, "app-00003", "argocd")
	if err != nil || len(tree.Nodes) < 12 {
		t.Fatalf("tree: %v %d", err, len(tree.Nodes))
	}
	mr, err := c.ManagedResources(ctx, "app-00003", "argocd", nil)
	if err != nil || len(mr) == 0 {
		t.Fatalf("managed: %v", err)
	}
	if _, err := c.GetApplication(ctx, "nope", "", ""); !argocd.IsNotFound(err) {
		t.Errorf("want not found, got %v", err)
	}
	if err := c.Sync(ctx, "app-00003", "argocd", argocd.SyncOptions{Prune: true, Resources: []argocd.ResourceRef{{Kind: "Service", Name: "x"}}}); err != nil {
		t.Fatal(err)
	}
	if err := c.Refresh(ctx, "app-00003", "argocd", true); err != nil {
		t.Fatal(err)
	}
	if err := c.SetAutoSync(ctx, "app-00003", "argocd", true); err != nil {
		t.Fatal(err)
	}
	if err := c.TerminateOperation(ctx, "app-00003", "argocd"); err != nil {
		t.Fatal(err)
	}
	if err := c.Rollback(ctx, "app-00003", "argocd", 1, false, true); err != nil {
		t.Fatal(err)
	}
	acts, err := c.ResourceActions(ctx, "app-00003", "argocd", argocd.ResourceRef{Kind: "Deployment", Name: "x"})
	if err != nil || len(acts) != 2 {
		t.Fatalf("actions: %v %v", acts, err)
	}
	if err := c.RunResourceAction(ctx, "app-00003", "argocd", argocd.ResourceRef{Kind: "Deployment", Name: "x"}, "restart"); err != nil {
		t.Fatal(err)
	}
	m, err := c.GetResource(ctx, "app-00003", "argocd", argocd.ResourceRef{Kind: "Pod", Name: "p", Namespace: "ns"})
	if err != nil || !strings.Contains(m, `"kind":"Pod"`) {
		t.Fatalf("resource: %v %s", err, m)
	}
	evs, err := c.Events(ctx, "app-00003", "argocd", nil)
	if err != nil || len(evs) != 2 || evs[0].When().IsZero() {
		t.Fatalf("events: %v %v", evs, err)
	}
	for _, f := range []func() error{
		func() error { _, err := c.ListProjects(ctx); return err },
		func() error { _, err := c.ListClusters(ctx); return err },
		func() error { _, err := c.ListRepositories(ctx); return err },
		func() error { _, err := c.UserInfo(ctx); return err },
		func() error { _, err := c.Version(ctx); return err },
		func() error { _, err := c.Settings(ctx); return err },
	} {
		if err := f(); err != nil {
			t.Error(err)
		}
	}
	if err := c.DeleteApplication(ctx, "app-00003", "argocd", true, "foreground"); err != nil {
		t.Fatal(err)
	}
	if fs.AppCount() != 19 {
		t.Errorf("delete: %d apps left", fs.AppCount())
	}
	if fs.CallCount("POST /api/v1/applications/app-00003/sync") != 1 {
		t.Error("sync not called")
	}
}

func TestUnauthorized(t *testing.T) {
	c, _ := newClient(t, fake.Config{Apps: 1, Token: "secret"})
	c.SetToken("wrong")
	_, err := c.ListApplications(context.Background(), "")
	if !argocd.IsUnauthorized(err) {
		t.Fatalf("want 401, got %v", err)
	}
	if !strings.Contains(err.Error(), "token is invalid") {
		t.Errorf("message not decoded: %v", err)
	}
}

func TestCreateSession(t *testing.T) {
	c, _ := newClient(t, fake.Config{Apps: 1, Username: "admin", Password: "pw"})
	if _, err := c.CreateSession(context.Background(), "admin", "bad"); !argocd.IsUnauthorized(err) {
		t.Fatalf("want 401, got %v", err)
	}
	tok, err := c.CreateSession(context.Background(), "admin", "pw")
	if err != nil || tok == "" {
		t.Fatal(err)
	}
	c.SetToken(tok)
	if _, err := c.ListApplications(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
}

func TestWatchApplications(t *testing.T) {
	c, fs := newClient(t, fake.Config{Apps: 5})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got := make(chan argocd.ApplicationWatchEvent, 10)
	go func() {
		_ = c.WatchApplications(ctx, "1", "", "", func(ev argocd.ApplicationWatchEvent) { got <- ev })
	}()
	time.Sleep(200 * time.Millisecond)
	fs.Touch("app-00001", "Degraded")
	select {
	case ev := <-got:
		if ev.Type != "MODIFIED" || ev.Application.Metadata.Name != "app-00001" || ev.Application.Status.Health.Status != "Degraded" {
			t.Errorf("event: %+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("no watch event")
	}
}

func TestWatchTreeAndLogs(t *testing.T) {
	c, _ := newClient(t, fake.Config{Apps: 2, ResourcesPerApp: 10})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	trees := make(chan *argocd.ApplicationTree, 1)
	go func() {
		_ = c.WatchResourceTree(ctx, "app-00001", "", func(tr *argocd.ApplicationTree) { trees <- tr })
	}()
	select {
	case tr := <-trees:
		if len(tr.Nodes) < 10 {
			t.Errorf("tree nodes %d", len(tr.Nodes))
		}
	case <-ctx.Done():
		t.Fatal("no tree")
	}
	n := 0
	err := c.PodLogs(ctx, "app-00001", "", argocd.LogOptions{PodName: "p", Namespace: "ns", Follow: false}, func(e argocd.LogEntry) { n++ })
	if err != nil || n != 20 {
		t.Errorf("logs: %v n=%d", err, n)
	}
}

func TestListFallsBackWhenProjectionDropsFields(t *testing.T) {
	fs := fake.New(fake.Config{Apps: 3})
	defer fs.Close()
	// A server that blanks spec.project when fields are requested, like Argo CD 2.14 did with nested paths.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/applications" && r.URL.Query().Get("fields") != "" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"metadata":{"resourceVersion":"1"},"items":[{"metadata":{"name":"a"},"status":{"sync":{"status":"Synced"}}}]}`))
			return
		}
		fs.ServeHTTP(w, r)
	}))
	defer srv.Close()
	c, _ := argocd.New(argocd.Options{Server: srv.URL})
	lst, err := c.ListApplications(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(lst.Items) != 3 || lst.Items[0].Spec.Project == "" || lst.Items[0].Status.Resources != nil {
		t.Fatalf("fallback not used: %+v", lst.Items[0])
	}
}
