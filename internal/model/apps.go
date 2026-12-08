package model

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
)

// AppItem wraps an application with precomputed, lower-cased search data so
// filtering thousands of applications does not allocate.
type AppItem struct {
	App    *argocd.Application
	Key    string
	search string
	fields map[string][]string
}

// NewAppItem builds an AppItem.
func NewAppItem(a *argocd.Application) *AppItem {
	lc := strings.ToLower
	it := &AppItem{App: a, Key: AppKey(a)}
	repo := a.RepoURL()
	dest := a.DestinationString()
	it.search = lc(a.Metadata.Name + " " + a.Spec.Project + " " + dest + " " + repo)
	labels := make([]string, 0, len(a.Metadata.Labels))
	for k, v := range a.Metadata.Labels {
		labels = append(labels, lc(k+"="+v))
	}
	auto := "false"
	if a.AutoSync() {
		auto = "true"
	}
	cluster := a.Spec.Destination.Name
	if cluster == "" {
		cluster = a.Spec.Destination.Server
	}
	it.fields = map[string][]string{
		"health":    {lc(a.Status.Health.Status)},
		"sync":      {lc(a.Status.Sync.Status)},
		"project":   {lc(a.Spec.Project)},
		"namespace": {lc(a.Spec.Destination.Namespace), lc(a.Metadata.Namespace)},
		"cluster":   {lc(cluster), lc(a.Spec.Destination.Server)},
		"repo":      {lc(repo)},
		"label":     labels,
		"phase":     {lc(a.Phase())},
		"auto":      {auto},
		"name":      {lc(a.Metadata.Name)},
		"image":     lowerAll(a.Status.Summary.Images),
	}
	return it
}

func lowerAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToLower(s)
	}
	return out
}

// SearchText implements Fielder.
func (it *AppItem) SearchText() string { return it.search }

// FieldValues implements Fielder.
func (it *AppItem) FieldValues(f string) []string { return it.fields[f] }

// AppKey returns namespace/name.
func AppKey(a *argocd.Application) string {
	return a.Metadata.Namespace + "/" + a.Metadata.Name
}

// AppStore holds the applications of one Argo CD instance. It is safe for
// concurrent use: the watch goroutine writes while the UI reads snapshots.
type AppStore struct {
	mu      sync.RWMutex
	items   map[string]*AppItem
	rv      string
	version uint64
	updated time.Time
}

// NewAppStore creates an empty store.
func NewAppStore() *AppStore {
	return &AppStore{items: map[string]*AppItem{}}
}

// Replace replaces the whole content (after a list call).
func (s *AppStore) Replace(list *argocd.ApplicationList) {
	m := make(map[string]*AppItem, len(list.Items))
	for i := range list.Items {
		it := NewAppItem(&list.Items[i])
		m[it.Key] = it
	}
	s.mu.Lock()
	s.items = m
	s.rv = list.Metadata.ResourceVersion
	s.version++
	s.updated = time.Now()
	s.mu.Unlock()
}

// Apply applies a watch event.
func (s *AppStore) Apply(ev argocd.ApplicationWatchEvent) {
	a := ev.Application
	s.mu.Lock()
	defer s.mu.Unlock()
	key := AppKey(&a)
	switch ev.Type {
	case "DELETED":
		if _, ok := s.items[key]; !ok {
			return
		}
		delete(s.items, key)
	default:
		cp := a
		s.items[key] = NewAppItem(&cp)
	}
	if a.Metadata.ResourceVersion != "" {
		s.rv = a.Metadata.ResourceVersion
	}
	s.version++
	s.updated = time.Now()
}

// ApplyBatch applies many events under a single lock.
func (s *AppStore) ApplyBatch(evs []argocd.ApplicationWatchEvent) {
	for _, ev := range evs {
		s.Apply(ev)
	}
}

// ResourceVersion returns the last seen resource version.
func (s *AppStore) ResourceVersion() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rv
}

// Version is incremented on every change.
func (s *AppStore) Version() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.version
}

// Len returns the number of applications.
func (s *AppStore) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.items)
}

// Get returns an application by key.
func (s *AppStore) Get(key string) *AppItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.items[key]
}

// Stats summarises health and sync counts.
type Stats struct {
	Total     int
	Health    map[string]int
	Sync      map[string]int
	Projects  []string
	Operating int
}

// Stats computes counts over all applications.
func (s *AppStore) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := Stats{Total: len(s.items), Health: map[string]int{}, Sync: map[string]int{}}
	projects := map[string]struct{}{}
	for _, it := range s.items {
		st.Health[it.App.Status.Health.Status]++
		st.Sync[it.App.Status.Sync.Status]++
		projects[it.App.Spec.Project] = struct{}{}
		if it.App.Phase() == "Running" {
			st.Operating++
		}
	}
	for p := range projects {
		st.Projects = append(st.Projects, p)
	}
	sort.Strings(st.Projects)
	return st
}

// Select returns the filtered and sorted applications.
func (s *AppStore) Select(q Query, sortBy SortSpec) []*AppItem {
	s.mu.RLock()
	out := make([]*AppItem, 0, len(s.items))
	for _, it := range s.items {
		if q.Empty() || q.Match(it) {
			out = append(out, it)
		}
	}
	s.mu.RUnlock()
	SortApps(out, sortBy)
	return out
}

// SortSpec describes a sort column and direction.
type SortSpec struct {
	Column string
	Desc   bool
}

var healthOrder = map[string]int{
	argocd.HealthDegraded: 0, argocd.HealthMissing: 1, argocd.HealthProgressing: 2,
	argocd.HealthUnknown: 3, argocd.HealthSuspended: 4, argocd.HealthHealthy: 5,
}

var syncOrder = map[string]int{argocd.SyncOutOfSync: 0, argocd.SyncUnknown: 1, argocd.SyncSynced: 2}

func rank(m map[string]int, k string) int {
	if v, ok := m[k]; ok {
		return v
	}
	return len(m)
}

// SortApps sorts in place. Ties are broken by name to keep the order stable
// between refreshes (important so the cursor does not jump).
func SortApps(items []*AppItem, spec SortSpec) {
	less := func(a, b *AppItem) int {
		switch spec.Column {
		case "health":
			return rank(healthOrder, a.App.Status.Health.Status) - rank(healthOrder, b.App.Status.Health.Status)
		case "sync":
			return rank(syncOrder, a.App.Status.Sync.Status) - rank(syncOrder, b.App.Status.Sync.Status)
		case "project":
			return strings.Compare(a.App.Spec.Project, b.App.Spec.Project)
		case "age", "activity":
			ta, tb := a.App.LastActivity(), b.App.LastActivity()
			if ta.Equal(tb) {
				return 0
			}
			if ta.After(tb) { // most recent first
				return -1
			}
			return 1
		case "destination":
			return strings.Compare(a.App.DestinationString(), b.App.DestinationString())
		}
		return strings.Compare(a.App.Metadata.Name, b.App.Metadata.Name)
	}
	sort.Slice(items, func(i, j int) bool {
		c := less(items[i], items[j])
		if c == 0 {
			c = strings.Compare(items[i].App.Metadata.Name, items[j].App.Metadata.Name)
			if c == 0 {
				c = strings.Compare(items[i].Key, items[j].Key)
			}
			return c < 0
		}
		if spec.Desc {
			return c > 0
		}
		return c < 0
	})
}
