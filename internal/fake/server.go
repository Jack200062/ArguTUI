// Package fake implements an in-memory Argo CD API server used for tests,
// performance benchmarks and demos. It generates any number of applications
// and resources and emits watch events to simulate a busy installation.
package fake

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
)

// Config configures the generated data.
type Config struct {
	Apps            int           // number of applications
	ResourcesPerApp int           // approximate number of tree nodes per app
	BigApp          string        // name of an extra app with BigAppResources nodes
	BigAppResources int           // nodes of BigApp
	Projects        int           // number of projects
	ChurnInterval   time.Duration // interval between random app updates (0 = none)
	Token           string        // accepted bearer token ("" = no auth)
	Username        string        // accepted username for /session
	Password        string
	Seed            int64
}

type appState struct {
	app  argocd.Application
	tree *argocd.ApplicationTree
}

// Server is the fake API server.
type Server struct {
	cfg     Config
	mu      sync.RWMutex
	apps    map[string]*appState
	order   []string
	rv      int64
	subsMu  sync.Mutex
	subs    map[chan argocd.ApplicationWatchEvent]string // chan -> app name filter
	stop    chan struct{}
	Calls   sync.Map // path -> *int64
	rnd     *rand.Rand
	rndMu   sync.Mutex
	session atomic.Value
}

var healths = []string{argocd.HealthHealthy, argocd.HealthHealthy, argocd.HealthHealthy, argocd.HealthHealthy,
	argocd.HealthProgressing, argocd.HealthDegraded, argocd.HealthMissing, argocd.HealthSuspended}

// New generates the data set.
func New(cfg Config) *Server {
	if cfg.Projects <= 0 {
		cfg.Projects = 5
	}
	if cfg.Seed == 0 {
		cfg.Seed = 42
	}
	s := &Server{cfg: cfg, apps: map[string]*appState{}, subs: map[chan argocd.ApplicationWatchEvent]string{},
		stop: make(chan struct{}), rnd: rand.New(rand.NewSource(cfg.Seed))}
	base := time.Now().Add(-72 * time.Hour)
	for i := 0; i < cfg.Apps; i++ {
		name := fmt.Sprintf("app-%05d", i)
		s.addApp(name, i, cfg.ResourcesPerApp, base)
	}
	if cfg.BigApp != "" {
		s.addApp(cfg.BigApp, cfg.Apps, cfg.BigAppResources, base)
	}
	if cfg.ChurnInterval > 0 {
		go s.churn()
	}
	return s
}

func (s *Server) intn(n int) int {
	s.rndMu.Lock()
	defer s.rndMu.Unlock()
	return s.rnd.Intn(n)
}

func (s *Server) addApp(name string, i, nres int, base time.Time) {
	proj := fmt.Sprintf("team-%d", i%s.cfg.Projects)
	h := healths[i%len(healths)]
	sync := argocd.SyncSynced
	if i%7 == 3 {
		sync = argocd.SyncOutOfSync
	}
	created := base.Add(time.Duration(i) * time.Second)
	rec := created.Add(time.Hour)
	ns := fmt.Sprintf("ns-%d", i%50)
	a := argocd.Application{
		Metadata: argocd.ObjectMeta{Name: name, Namespace: "argocd", CreationTimestamp: created,
			Labels: map[string]string{"team": proj, "tier": []string{"web", "db", "cache"}[i%3]}},
		Spec: argocd.AppSpec{Project: proj, Source: &argocd.AppSource{RepoURL: "https://github.com/example/" + proj + ".git", Path: "apps/" + name, TargetRevision: "HEAD"},
			Destination: argocd.Destination{Server: "https://kubernetes.default.svc", Namespace: ns}},
		Status: argocd.AppStatus{Sync: argocd.SyncStatus{Status: sync, Revision: fmt.Sprintf("%040x", i*7919+1)},
			Health: argocd.HealthStatus{Status: h}, ReconciledAt: &rec},
	}
	if i%2 == 0 {
		a.Spec.SyncPolicy = &argocd.SyncPolicy{}
		a.Spec.SyncPolicy.Automated = &struct {
			Prune    bool `json:"prune,omitempty"`
			SelfHeal bool `json:"selfHeal,omitempty"`
		}{Prune: true}
	}
	if h == argocd.HealthDegraded {
		a.Status.Conditions = []argocd.AppCondition{{Type: "SyncError", Message: "one or more objects failed to apply"}}
	}
	for k := 0; k < 3; k++ {
		a.Status.History = append(a.Status.History, argocd.RevisionHistory{ID: int64(k + 1), Revision: fmt.Sprintf("%040x", i*31+k),
			DeployedAt: created.Add(time.Duration(k) * time.Hour), Source: a.Spec.Source})
	}
	a.Status.Summary.Images = []string{"nginx:1.27", "busybox:1.36"}
	st := &appState{app: a}
	st.tree = genTree(name, ns, nres, &st.app, h)
	s.rv++
	st.app.Metadata.ResourceVersion = strconv.FormatInt(s.rv, 10)
	s.apps[name] = st
	s.order = append(s.order, name)
}

// genTree builds Deployments -> ReplicaSets -> Pods plus Services/ConfigMaps.
func genTree(app, ns string, n int, a *argocd.Application, health string) *argocd.ApplicationTree {
	t := &argocd.ApplicationTree{}
	if n <= 0 {
		return t
	}
	uid := 0
	next := func() string { uid++; return fmt.Sprintf("%s-uid-%d", app, uid) }
	add := func(kind, group, name string, parent *argocd.ResourceRef, h string) argocd.ResourceRef {
		ref := argocd.ResourceRef{Group: group, Version: "v1", Kind: kind, Namespace: ns, Name: name, UID: next()}
		if group == "apps" {
			ref.Version = "v1"
		}
		node := argocd.ResourceNode{ResourceRef: ref, Health: &argocd.HealthStatus{Status: h}}
		now := time.Now().Add(-time.Duration(uid) * time.Minute)
		node.CreatedAt = &now
		if parent != nil {
			node.ParentRefs = []argocd.ResourceRef{*parent}
		}
		if kind == "Pod" {
			node.Info = []argocd.InfoItem{{Name: "Status Reason", Value: "Running"}, {Name: "Containers", Value: "2/2"}, {Name: "Restart Count", Value: "0"}}
			node.Images = []string{"nginx:1.27"}
		}
		t.Nodes = append(t.Nodes, node)
		return ref
	}
	managed := func(ref argocd.ResourceRef, h string, outOfSync bool) {
		st := argocd.SyncSynced
		if outOfSync {
			st = argocd.SyncOutOfSync
		}
		a.Status.Resources = append(a.Status.Resources, argocd.ResourceStatus{Group: ref.Group, Version: ref.Version, Kind: ref.Kind,
			Namespace: ref.Namespace, Name: ref.Name, Status: st, Health: &argocd.HealthStatus{Status: h}})
	}
	count := 0
	for d := 0; count < n; d++ {
		h := argocd.HealthHealthy
		if d == 0 {
			h = health
		}
		dep := add("Deployment", "apps", fmt.Sprintf("%s-web-%d", app, d), nil, h)
		managed(dep, h, d == 0 && a.Status.Sync.Status == argocd.SyncOutOfSync)
		svc := add("Service", "", fmt.Sprintf("%s-svc-%d", app, d), nil, argocd.HealthHealthy)
		managed(svc, argocd.HealthHealthy, false)
		cm := add("ConfigMap", "", fmt.Sprintf("%s-cfg-%d", app, d), nil, "")
		managed(cm, "", false)
		rs := add("ReplicaSet", "apps", fmt.Sprintf("%s-web-%d-7d9f8", app, d), &dep, h)
		count += 4
		for p := 0; p < 6 && count < n; p++ {
			add("Pod", "", fmt.Sprintf("%s-web-%d-7d9f8-%05d", app, d, p), &rs, h)
			count++
		}
	}
	return t
}

// Close stops background goroutines.
func (s *Server) Close() {
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
}

func (s *Server) churn() {
	t := time.NewTicker(s.cfg.ChurnInterval)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.mu.RLock()
			n := len(s.order)
			s.mu.RUnlock()
			if n == 0 {
				continue
			}
			name := s.order[s.intn(n)]
			s.update(name, func(a *argocd.Application) {
				a.Status.Health.Status = healths[s.intn(len(healths))]
				now := time.Now()
				a.Status.ReconciledAt = &now
			})
		}
	}
}

// update mutates an app and notifies watchers.
func (s *Server) update(name string, fn func(a *argocd.Application)) bool {
	s.mu.Lock()
	st, ok := s.apps[name]
	if !ok {
		s.mu.Unlock()
		return false
	}
	fn(&st.app)
	s.rv++
	st.app.Metadata.ResourceVersion = strconv.FormatInt(s.rv, 10)
	cp := st.app
	s.mu.Unlock()
	s.broadcast(argocd.ApplicationWatchEvent{Type: "MODIFIED", Application: cp})
	return true
}

func (s *Server) broadcast(ev argocd.ApplicationWatchEvent) {
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	for ch, filter := range s.subs {
		if filter != "" && filter != ev.Application.Metadata.Name {
			continue
		}
		select {
		case ch <- ev:
		default: // slow consumer: drop
		}
	}
}

// CallCount returns how often a path prefix was requested.
func (s *Server) CallCount(path string) int64 {
	if v, ok := s.Calls.Load(path); ok {
		return atomic.LoadInt64(v.(*int64))
	}
	return 0
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	v, _ := s.Calls.LoadOrStore(r.Method+" "+r.URL.Path, new(int64))
	atomic.AddInt64(v.(*int64), 1)
	p := r.URL.Path
	public := p == "/api/version" || p == "/api/v1/settings" || (p == "/api/v1/session" && r.Method == http.MethodPost)
	if !public && !s.authorized(r) {
		writeErr(w, http.StatusUnauthorized, "invalid session: token is invalid")
		return
	}
	switch {
	case p == "/api/version":
		writeJSON(w, map[string]string{"Version": "v2.14.3+fake"})
	case p == "/api/v1/settings":
		writeJSON(w, map[string]interface{}{"url": "https://fake"})
	case p == "/api/v1/session" && r.Method == http.MethodPost:
		var body struct{ Username, Password string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Username != s.cfg.Username || body.Password != s.cfg.Password || s.cfg.Username == "" {
			writeErr(w, http.StatusUnauthorized, "Invalid username or password")
			return
		}
		tok := fmt.Sprintf("session-%d", time.Now().UnixNano())
		s.session.Store(tok)
		writeJSON(w, map[string]string{"token": tok})
	case p == "/api/v1/session/userinfo":
		writeJSON(w, map[string]interface{}{"loggedIn": true, "username": "admin"})
	case p == "/api/v1/applications" && r.Method == http.MethodGet:
		s.list(w, r)
	case p == "/api/v1/stream/applications":
		s.watch(w, r)
	case strings.HasPrefix(p, "/api/v1/stream/applications/") && strings.HasSuffix(p, "/resource-tree"):
		s.watchTree(w, r, strings.TrimSuffix(strings.TrimPrefix(p, "/api/v1/stream/applications/"), "/resource-tree"))
	case strings.HasPrefix(p, "/api/v1/applications/"):
		s.app(w, r, strings.TrimPrefix(p, "/api/v1/applications/"))
	case p == "/api/v1/projects":
		var items []argocd.Project
		for i := 0; i < s.cfg.Projects; i++ {
			var pr argocd.Project
			pr.Metadata.Name = fmt.Sprintf("team-%d", i)
			pr.Spec.Description = "Project of team " + strconv.Itoa(i)
			pr.Spec.SourceRepos = []string{"*"}
			items = append(items, pr)
		}
		writeJSON(w, map[string]interface{}{"items": items})
	case p == "/api/v1/clusters":
		var c argocd.Cluster
		c.Name, c.Server = "in-cluster", "https://kubernetes.default.svc"
		c.Info.ConnectionState.Status = "Successful"
		c.Info.ServerVersion = "1.32"
		c.Info.ApplicationsCount = int64(len(s.order))
		writeJSON(w, map[string]interface{}{"items": []argocd.Cluster{c}})
	case p == "/api/v1/applicationsets":
		writeJSON(w, map[string]interface{}{"items": []map[string]interface{}{{
			"metadata": map[string]interface{}{"name": "per-cluster", "namespace": "argocd", "creationTimestamp": time.Now().Add(-time.Hour)},
			"spec":     map[string]interface{}{"generators": []map[string]interface{}{{"clusters": map[string]interface{}{}}}},
			"status":   map[string]interface{}{"conditions": []map[string]string{{"type": "ResourcesUpToDate", "status": "True", "message": "All applications have been generated successfully"}}},
		}}})
	case p == "/api/v1/repositories":
		var items []argocd.Repository
		for i := 0; i < s.cfg.Projects; i++ {
			var rp argocd.Repository
			rp.Repo = fmt.Sprintf("https://github.com/example/team-%d.git", i)
			rp.ConnectionState.Status = "Successful"
			items = append(items, rp)
		}
		writeJSON(w, map[string]interface{}{"items": items})
	default:
		writeErr(w, http.StatusNotFound, "not found: "+p)
	}
}

func (s *Server) authorized(r *http.Request) bool {
	if s.cfg.Token == "" && s.cfg.Username == "" {
		return true
	}
	h := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if h == "" {
		return false
	}
	if s.cfg.Token != "" && h == s.cfg.Token {
		return true
	}
	if t, ok := s.session.Load().(string); ok && h == t {
		return true
	}
	return false
}

func writeJSON(w http.ResponseWriter, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": msg, "message": msg, "code": code})
}

// slim emulates the server side "fields" projection used by the list call.
func slim(a argocd.Application) argocd.Application {
	a.Status.Resources = nil
	a.Status.History = nil
	return a
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	fields := r.URL.Query().Get("fields") != ""
	s.mu.RLock()
	out := argocd.ApplicationList{Items: make([]argocd.Application, 0, len(s.order))}
	out.Metadata.ResourceVersion = strconv.FormatInt(s.rv, 10)
	for _, n := range s.order {
		a := s.apps[n].app
		if fields {
			a = slim(a)
		}
		out.Items = append(out.Items, a)
	}
	s.mu.RUnlock()
	writeJSON(w, out)
}

func (s *Server) streamWriter(w http.ResponseWriter) (func(v interface{}) error, bool) {
	fl, ok := w.(http.Flusher)
	if !ok {
		return nil, false
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	fl.Flush()
	enc := json.NewEncoder(w)
	return func(v interface{}) error {
		if err := enc.Encode(map[string]interface{}{"result": v}); err != nil {
			return err
		}
		fl.Flush()
		return nil
	}, true
}

func (s *Server) watch(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	ch := make(chan argocd.ApplicationWatchEvent, 1024)
	s.subsMu.Lock()
	s.subs[ch] = name
	s.subsMu.Unlock()
	defer func() {
		s.subsMu.Lock()
		delete(s.subs, ch)
		s.subsMu.Unlock()
	}()
	send, ok := s.streamWriter(w)
	if !ok {
		return
	}
	if name != "" {
		s.mu.RLock()
		st, ok := s.apps[name]
		var cp argocd.Application
		if ok {
			cp = st.app
		}
		s.mu.RUnlock()
		if ok {
			_ = send(argocd.ApplicationWatchEvent{Type: "ADDED", Application: cp})
		}
	}
	fields := r.URL.Query().Get("fields") != ""
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.stop:
			return
		case ev := <-ch:
			if fields {
				ev.Application = slim(ev.Application)
			}
			if send(ev) != nil {
				return
			}
		}
	}
}

func (s *Server) watchTree(w http.ResponseWriter, r *http.Request, name string) {
	s.mu.RLock()
	st, ok := s.apps[name]
	s.mu.RUnlock()
	if !ok {
		writeErr(w, http.StatusNotFound, "app not found")
		return
	}
	send, ok := s.streamWriter(w)
	if !ok {
		return
	}
	_ = send(st.tree)
	select {
	case <-r.Context().Done():
	case <-s.stop:
	}
}

func (s *Server) app(w http.ResponseWriter, r *http.Request, rest string) {
	name, sub, _ := strings.Cut(rest, "/")
	s.mu.RLock()
	st, ok := s.apps[name]
	s.mu.RUnlock()
	if !ok {
		writeErr(w, http.StatusNotFound, fmt.Sprintf("applications.argoproj.io %q not found", name))
		return
	}
	q := r.URL.Query()
	switch {
	case sub == "" && r.Method == http.MethodGet:
		s.mu.RLock()
		a := st.app
		s.mu.RUnlock()
		writeJSON(w, a)
	case sub == "" && r.Method == http.MethodDelete:
		s.mu.Lock()
		delete(s.apps, name)
		for i, n := range s.order {
			if n == name {
				s.order = append(s.order[:i], s.order[i+1:]...)
				break
			}
		}
		s.rv++
		a := st.app
		s.mu.Unlock()
		s.broadcast(argocd.ApplicationWatchEvent{Type: "DELETED", Application: a})
		writeJSON(w, map[string]string{})
	case sub == "" && r.Method == http.MethodPatch:
		var body struct{ Patch string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.update(name, func(a *argocd.Application) {
			if strings.Contains(body.Patch, `"automated":null`) {
				a.Spec.SyncPolicy = nil
			} else {
				a.Spec.SyncPolicy = &argocd.SyncPolicy{}
				a.Spec.SyncPolicy.Automated = &struct {
					Prune    bool `json:"prune,omitempty"`
					SelfHeal bool `json:"selfHeal,omitempty"`
				}{}
			}
		})
		writeJSON(w, s.snapshot(st))
	case sub == "resource-tree":
		writeJSON(w, st.tree)
	case sub == "sync" && r.Method == http.MethodPost:
		now := time.Now()
		s.update(name, func(a *argocd.Application) {
			a.Status.OperationState = &argocd.OperationState{Phase: "Running", Message: "syncing", StartedAt: &now}
		})
		go func() {
			time.Sleep(300 * time.Millisecond)
			s.update(name, func(a *argocd.Application) {
				fin := time.Now()
				a.Status.OperationState = &argocd.OperationState{Phase: "Succeeded", Message: "successfully synced", StartedAt: &now, FinishedAt: &fin}
				a.Status.Sync.Status = argocd.SyncSynced
				res := append([]argocd.ResourceStatus(nil), a.Status.Resources...) // copy: old snapshots are shared
				for i := range res {
					res[i].Status = argocd.SyncSynced
				}
				a.Status.Resources = res
			})
		}()
		writeJSON(w, s.snapshot(st))
	case sub == "rollback" && r.Method == http.MethodPost:
		writeJSON(w, s.snapshot(st))
	case sub == "operation" && r.Method == http.MethodDelete:
		s.update(name, func(a *argocd.Application) {
			if a.Status.OperationState != nil {
				a.Status.OperationState.Phase = "Terminating"
			}
		})
		writeJSON(w, map[string]string{})
	case sub == "managed-resources":
		s.managed(w, st, q)
	case sub == "resource" && r.Method == http.MethodGet:
		m := map[string]interface{}{"apiVersion": "v1", "kind": q.Get("kind"),
			"metadata": map[string]interface{}{"name": q.Get("resourceName"), "namespace": q.Get("namespace"), "managedFields": []string{"x"}},
			"spec":     map[string]interface{}{"replicas": 2, "containers": []map[string]string{{"name": "web", "image": "nginx:1.27"}, {"name": "sidecar", "image": "busybox"}}},
			"status":   map[string]interface{}{"phase": "Running"}}
		b, _ := json.Marshal(m)
		writeJSON(w, map[string]string{"manifest": string(b)})
	case sub == "resource" && r.Method == http.MethodDelete:
		writeJSON(w, map[string]string{})
	case sub == "resource/actions" && r.Method == http.MethodGet:
		writeJSON(w, map[string]interface{}{"actions": []argocd.ResourceAction{{Name: "restart"}, {Name: "pause", Disabled: true}}})
	case sub == "resource/actions" && r.Method == http.MethodPost:
		writeJSON(w, map[string]string{})
	case sub == "events":
		now := time.Now()
		writeJSON(w, map[string]interface{}{"items": []argocd.Event{
			{Type: "Normal", Reason: "ScalingReplicaSet", Message: "Scaled up replica set to 2", Count: 1, LastTimestamp: &now,
				InvolvedObject: argocd.ResourceRef{Kind: "Deployment", Name: name + "-web-0"}},
			{Type: "Warning", Reason: "BackOff", Message: "Back-off restarting failed container", Count: 5, LastTimestamp: &now,
				InvolvedObject: argocd.ResourceRef{Kind: "Pod", Name: name + "-web-0-7d9f8-00000"}},
		}})
	case sub == "logs":
		s.logs(w, r, q)
	default:
		writeErr(w, http.StatusNotFound, "not found: "+sub)
	}
}

func (s *Server) managed(w http.ResponseWriter, st *appState, q map[string][]string) {
	get := func(k string) string {
		if v := q[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	var items []argocd.ManagedResource
	s.mu.RLock()
	res := append([]argocd.ResourceStatus(nil), st.app.Status.Resources...)
	s.mu.RUnlock()
	for _, rs := range res {
		if n := get("name"); n != "" && (n != rs.Name || get("kind") != rs.Kind) {
			continue
		}
		obj := map[string]interface{}{"apiVersion": "v1", "kind": rs.Kind,
			"metadata": map[string]interface{}{"name": rs.Name, "namespace": rs.Namespace, "labels": map[string]string{"app": st.app.Metadata.Name}},
			"spec":     map[string]interface{}{"replicas": 2, "image": "nginx:1.27"}}
		target, _ := json.Marshal(obj)
		live := target
		if rs.Status == argocd.SyncOutOfSync {
			obj["spec"] = map[string]interface{}{"replicas": 3, "image": "nginx:1.26"}
			live, _ = json.Marshal(obj)
		}
		items = append(items, argocd.ManagedResource{Group: rs.Group, Kind: rs.Kind, Namespace: rs.Namespace, Name: rs.Name,
			TargetState: string(target), LiveState: string(live), NormalizedLiveState: string(live)})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	writeJSON(w, map[string]interface{}{"items": items})
}

func (s *Server) logs(w http.ResponseWriter, r *http.Request, q map[string][]string) {
	send, ok := s.streamWriter(w)
	if !ok {
		return
	}
	pod := ""
	if v := q["podName"]; len(v) > 0 {
		pod = v[0]
	}
	if pod == "" {
		pod = "pod-0"
	}
	follow := len(q["follow"]) > 0 && q["follow"][0] == "true"
	for i := 0; i < 20; i++ {
		now := time.Now()
		if send(argocd.LogEntry{Content: fmt.Sprintf("GET /healthz 200 request=%d", i), TimeStamp: &now, PodName: pod}) != nil {
			return
		}
	}
	if !follow {
		_ = send(argocd.LogEntry{Last: true})
		return
	}
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for i := 20; ; i++ {
		select {
		case <-r.Context().Done():
			return
		case <-s.stop:
			return
		case <-t.C:
			now := time.Now()
			if send(argocd.LogEntry{Content: fmt.Sprintf("GET /api 200 request=%d", i), TimeStamp: &now, PodName: pod}) != nil {
				return
			}
		}
	}
}

func (s *Server) snapshot(st *appState) argocd.Application {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return st.app
}

// AppCount returns the number of applications.
func (s *Server) AppCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.order)
}

// Touch modifies an app (health) and emits a watch event.
func (s *Server) Touch(name, health string) bool {
	return s.update(name, func(a *argocd.Application) { a.Status.Health.Status = health })
}
