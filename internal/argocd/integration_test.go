//go:build integration

// Integration tests against a real Argo CD API server.
//
//	ARGUTUI_IT_SERVER=https://localhost:8080 ARGUTUI_IT_TOKEN=... \
//	  go test -tags integration ./internal/argocd -run Integration -v
//
// hack/kind-argocd.sh creates a local cluster with Argo CD and a sample app.
package argocd_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
)

func itClient(t *testing.T) *argocd.Client {
	srv := os.Getenv("ARGUTUI_IT_SERVER")
	if srv == "" {
		t.Skip("ARGUTUI_IT_SERVER not set")
	}
	c, err := argocd.New(argocd.Options{Server: srv, Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	tok := os.Getenv("ARGUTUI_IT_TOKEN")
	if tok == "" {
		tok, err = c.CreateSession(context.Background(), "admin", os.Getenv("ARGUTUI_IT_PASSWORD"))
		if err != nil {
			t.Fatal(err)
		}
	}
	c.SetToken(tok)
	return c
}

func TestIntegrationReadOnlyAPI(t *testing.T) {
	c := itClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ver, err := c.Version(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("server version %s", ver)
	ui, err := c.UserInfo(ctx)
	if err != nil || !ui.LoggedIn {
		t.Fatalf("userinfo: %+v %v", ui, err)
	}
	lst, err := c.ListApplications(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d applications, rv=%s", len(lst.Items), lst.Metadata.ResourceVersion)
	if _, err := c.ListProjects(ctx); err != nil {
		t.Error(err)
	}
	if _, err := c.ListClusters(ctx); err != nil {
		t.Error(err)
	}
	if _, err := c.ListRepositories(ctx); err != nil {
		t.Error(err)
	}
	if len(lst.Items) == 0 {
		t.Skip("no applications to inspect")
	}
	a := lst.Items[0]
	if a.Status.Sync.Status == "" || a.Spec.Project == "" {
		t.Errorf("field projection lost data: %+v", a)
	}
	full, err := c.GetApplication(ctx, a.Metadata.Name, a.Metadata.Namespace, "")
	if err != nil {
		t.Fatal(err)
	}
	tree, err := c.ResourceTree(ctx, a.Metadata.Name, a.Metadata.Namespace)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("app %s: %d managed resources, %d tree nodes", a.Metadata.Name, len(full.Status.Resources), len(tree.Nodes))
	if _, err := c.ManagedResources(ctx, a.Metadata.Name, a.Metadata.Namespace, nil); err != nil {
		t.Error(err)
	}
	if _, err := c.Events(ctx, a.Metadata.Name, a.Metadata.Namespace, nil); err != nil {
		t.Error(err)
	}
	for _, n := range tree.Nodes {
		if n.Kind == "Pod" {
			got := 0
			lctx, lcancel := context.WithTimeout(ctx, 10*time.Second)
			err := c.PodLogs(lctx, a.Metadata.Name, a.Metadata.Namespace, argocd.LogOptions{Namespace: n.Namespace, PodName: n.Name, TailLines: 5},
				func(argocd.LogEntry) { got++ })
			lcancel()
			t.Logf("logs of %s: %d lines, err=%v", n.Name, got, err)
			break
		}
	}
	// Watch must deliver at least the refresh we trigger.
	wctx, wcancel := context.WithTimeout(ctx, 30*time.Second)
	defer wcancel()
	events := make(chan struct{}, 1)
	go func() {
		_ = c.WatchApplications(wctx, lst.Metadata.ResourceVersion, "", "", func(argocd.ApplicationWatchEvent) {
			select {
			case events <- struct{}{}:
			default:
			}
		})
	}()
	time.Sleep(time.Second)
	if err := c.Refresh(ctx, a.Metadata.Name, a.Metadata.Namespace, false); err != nil {
		t.Fatal(err)
	}
	select {
	case <-events:
	case <-wctx.Done():
		t.Error("no watch event after refresh")
	}
}

func TestIntegrationSync(t *testing.T) {
	app := os.Getenv("ARGUTUI_IT_SYNC_APP")
	if app == "" {
		t.Skip("ARGUTUI_IT_SYNC_APP not set")
	}
	c := itClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := c.Sync(ctx, app, "", argocd.SyncOptions{Prune: true}); err != nil {
		t.Fatal(err)
	}
	for ctx.Err() == nil {
		a, err := c.GetApplication(ctx, app, "", "")
		if err != nil {
			t.Fatal(err)
		}
		if a.Status.OperationState != nil && a.Status.OperationState.Phase == "Succeeded" {
			return
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatal("sync did not succeed")
}
