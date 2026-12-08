package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
)

func mkApp(name, proj, health, sync string) argocd.Application {
	a := argocd.Application{}
	a.Metadata.Name, a.Metadata.Namespace = name, "argocd"
	a.Metadata.Labels = map[string]string{"team": proj}
	a.Spec.Project = proj
	a.Spec.Destination.Server = "https://kubernetes.default.svc"
	a.Spec.Destination.Namespace = "ns-" + name
	a.Status.Health.Status, a.Status.Sync.Status = health, sync
	return a
}

func TestParseQuery(t *testing.T) {
	q := ParseQuery("web !db h:degraded,missing proj:team-a l:tier=web")
	if len(q.Terms) != 5 {
		t.Fatalf("terms: %+v", q.Terms)
	}
	if q.Terms[1].Field != "" || !q.Terms[1].Negate {
		t.Errorf("negated text: %+v", q.Terms[1])
	}
	if q.Terms[2].Field != "health" || len(q.Terms[2].Values) != 2 {
		t.Errorf("health: %+v", q.Terms[2])
	}
	if q.Terms[4].Field != "label" || q.Terms[4].Values[0] != "tier=web" {
		t.Errorf("label: %+v", q.Terms[4])
	}
	// unknown field is treated as free text
	if q := ParseQuery("foo:bar"); q.Terms[0].Field != "" || q.Terms[0].Values[0] != "foo:bar" {
		t.Errorf("unknown field: %+v", q.Terms)
	}
	if !ParseQuery("   ").Empty() {
		t.Error("blank query should be empty")
	}
}

func TestQueryMatch(t *testing.T) {
	a := mkApp("payments-web", "team-a", "Degraded", "OutOfSync")
	a.Metadata.Labels["tier"] = "web"
	it := NewAppItem(&a)
	cases := map[string]bool{
		"":                    true,
		"payments":            true,
		"PAYMENTS":            true,
		"!payments":           false,
		"orders":              false,
		"h:degraded":          true,
		"health:healthy":      false,
		"!health:healthy":     true,
		"s:out":               true,
		"proj:team-b,team-a":  true,
		"l:tier=web":          true,
		"l:tier":              true,
		"l:tier=db":           false,
		"auto:false":          true,
		"cluster:https://kub": true,
		"payments h:degraded": true,
		"payments h:healthy":  false,
		"ns:ns-payments":      true,
	}
	for q, want := range cases {
		if got := ParseQuery(q).Match(it); got != want {
			t.Errorf("%q: got %v want %v", q, got, want)
		}
	}
}

func TestStoreSelectSortAndWatch(t *testing.T) {
	s := NewAppStore()
	lst := &argocd.ApplicationList{Metadata: argocd.ListMeta{ResourceVersion: "10"}}
	lst.Items = []argocd.Application{
		mkApp("c", "p1", "Healthy", "Synced"),
		mkApp("a", "p2", "Degraded", "OutOfSync"),
		mkApp("b", "p1", "Progressing", "Synced"),
	}
	s.Replace(lst)
	if s.Len() != 3 || s.ResourceVersion() != "10" {
		t.Fatalf("len=%d rv=%s", s.Len(), s.ResourceVersion())
	}
	names := func(items []*AppItem) string {
		out := ""
		for _, i := range items {
			out += i.App.Metadata.Name
		}
		return out
	}
	if got := names(s.Select(Query{}, SortSpec{Column: "name"})); got != "abc" {
		t.Errorf("name sort: %s", got)
	}
	if got := names(s.Select(Query{}, SortSpec{Column: "name", Desc: true})); got != "cba" {
		t.Errorf("name desc: %s", got)
	}
	if got := names(s.Select(Query{}, SortSpec{Column: "health"})); got != "abc" {
		t.Errorf("health sort: %s", got)
	}
	if got := names(s.Select(ParseQuery("proj:p1"), SortSpec{Column: "name"})); got != "bc" {
		t.Errorf("filter: %s", got)
	}
	v := s.Version()
	upd := mkApp("d", "p3", "Healthy", "Synced")
	upd.Metadata.ResourceVersion = "11"
	s.Apply(argocd.ApplicationWatchEvent{Type: "ADDED", Application: upd})
	del := mkApp("a", "p2", "", "")
	s.Apply(argocd.ApplicationWatchEvent{Type: "DELETED", Application: del})
	if s.Len() != 3 || s.Version() == v || s.ResourceVersion() != "11" {
		t.Errorf("after events len=%d rv=%s", s.Len(), s.ResourceVersion())
	}
	st := s.Stats()
	if st.Total != 3 || st.Health["Healthy"] != 2 || len(st.Projects) != 2 {
		t.Errorf("stats %+v", st)
	}
}

func TestSortByAgeMostRecentFirst(t *testing.T) {
	now := time.Now()
	mk := func(n string, d time.Duration) *AppItem {
		a := mkApp(n, "p", "Healthy", "Synced")
		ts := now.Add(-d)
		a.Status.ReconciledAt = &ts
		return NewAppItem(&a)
	}
	items := []*AppItem{mk("old", time.Hour), mk("new", time.Minute), mk("mid", 10*time.Minute)}
	SortApps(items, SortSpec{Column: "age"})
	if items[0].App.Metadata.Name != "new" || items[2].App.Metadata.Name != "old" {
		t.Errorf("order: %s %s %s", items[0].App.Metadata.Name, items[1].App.Metadata.Name, items[2].App.Metadata.Name)
	}
}

func sampleTree() (*argocd.ApplicationTree, []argocd.ResourceStatus) {
	dep := argocd.ResourceRef{Group: "apps", Kind: "Deployment", Namespace: "ns", Name: "web", UID: "1"}
	rs := argocd.ResourceRef{Group: "apps", Kind: "ReplicaSet", Namespace: "ns", Name: "web-1", UID: "2"}
	pod := argocd.ResourceRef{Kind: "Pod", Namespace: "ns", Name: "web-1-a", UID: "3"}
	svc := argocd.ResourceRef{Kind: "Service", Namespace: "ns", Name: "web", UID: "4"}
	tree := &argocd.ApplicationTree{Nodes: []argocd.ResourceNode{
		{ResourceRef: pod, ParentRefs: []argocd.ResourceRef{rs}, Health: &argocd.HealthStatus{Status: "Degraded"}},
		{ResourceRef: rs, ParentRefs: []argocd.ResourceRef{dep}},
		{ResourceRef: dep, Health: &argocd.HealthStatus{Status: "Healthy"}},
		{ResourceRef: svc},
	}}
	st := []argocd.ResourceStatus{
		{Group: "apps", Kind: "Deployment", Namespace: "ns", Name: "web", Status: "OutOfSync"},
		{Kind: "Service", Namespace: "ns", Name: "web", Status: "Synced"},
		{Kind: "ConfigMap", Namespace: "ns", Name: "missing-cm", Status: "OutOfSync"},
	}
	return tree, st
}

func TestBuildTreeAndFlatten(t *testing.T) {
	tree, st := sampleTree()
	tr := BuildTree(tree, st)
	if len(tr.All) != 5 {
		t.Fatalf("nodes: %d", len(tr.All))
	}
	if len(tr.Roots) != 3 { // configmap, service, deployment
		t.Fatalf("roots: %d", len(tr.Roots))
	}
	if tr.Roots[0].Ref.Kind != "ConfigMap" || tr.Roots[0].Health != "Missing" || !tr.Roots[0].Managed {
		t.Errorf("missing managed resource: %+v", tr.Roots[0])
	}
	rows := tr.Flatten(FlattenOptions{DefaultExpanded: true})
	if len(rows) != 5 {
		t.Fatalf("expanded rows: %d", len(rows))
	}
	if rows[4].Node.Ref.Kind != "Pod" || rows[4].Node.Depth != 2 || rows[4].Prefix == "" {
		t.Errorf("pod row: %+v", rows[4])
	}
	rows = tr.Flatten(FlattenOptions{DefaultExpanded: false})
	if len(rows) != 3 {
		t.Errorf("collapsed rows: %d", len(rows))
	}
	exp := map[string]bool{tr.Roots[2].Key(): true}
	if rows = tr.Flatten(FlattenOptions{Expanded: exp}); len(rows) != 4 {
		t.Errorf("one expanded: %d", len(rows))
	}
	// filter shows matches plus ancestors, regardless of collapse state
	rows = tr.Flatten(FlattenOptions{Query: ParseQuery("kind:pod")})
	if len(rows) != 3 || rows[2].Node.Ref.Kind != "Pod" {
		t.Errorf("filtered rows: %d", len(rows))
	}
	rows = tr.Flatten(FlattenOptions{Flat: true, Query: ParseQuery("h:degraded")})
	if len(rows) != 1 {
		t.Errorf("flat filtered: %d", len(rows))
	}
	h, oos := tr.Counts()
	if h["Degraded"] != 1 || oos != 2 {
		t.Errorf("counts %v %d", h, oos)
	}
}

func TestBuildTreeCycleSafe(t *testing.T) {
	a := argocd.ResourceRef{Kind: "A", Name: "a", UID: "a"}
	b := argocd.ResourceRef{Kind: "B", Name: "b", UID: "b"}
	tree := &argocd.ApplicationTree{Nodes: []argocd.ResourceNode{
		{ResourceRef: a, ParentRefs: []argocd.ResourceRef{b}},
		{ResourceRef: b, ParentRefs: []argocd.ResourceRef{a}},
	}}
	tr := BuildTree(tree, nil)
	if rows := tr.Flatten(FlattenOptions{DefaultExpanded: true}); len(rows) != 2 {
		t.Fatalf("cycle rows: %d", len(rows))
	}
}

func BenchmarkSelect10k(b *testing.B) {
	s := NewAppStore()
	lst := &argocd.ApplicationList{}
	for i := 0; i < 10000; i++ {
		lst.Items = append(lst.Items, mkApp(fmt.Sprintf("app-%05d", i), fmt.Sprintf("p%d", i%20), "Healthy", "Synced"))
	}
	s.Replace(lst)
	q := ParseQuery("app-0 !h:degraded proj:p1")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Select(q, SortSpec{Column: "name"})
	}
}

func TestNaturalCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"app-2", "app-10", -1}, {"app-10", "app-2", 1}, {"a", "a", 0}, {"a1b2", "a1b10", -1},
		{"web-007", "web-7", 0}, {"abc", "abd", -1}, {"ab", "abc", -1}, {"x9", "x10y", -1},
	}
	for _, c := range cases {
		if got := NaturalCompare(c.a, c.b); got != c.want {
			t.Errorf("%s vs %s: %d want %d", c.a, c.b, got, c.want)
		}
	}
}
