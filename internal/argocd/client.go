package argocd

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// AppListFields limits the application list payload to what the list view
// needs. status.resources and status.history are omitted: on large
// installations they make up most of the payload.
var AppListFields = []string{
	"metadata.resourceVersion",
	"items.metadata.name",
	"items.metadata.namespace",
	"items.metadata.labels",
	"items.metadata.creationTimestamp",
	"items.metadata.deletionTimestamp",
	// Argo CD 2.14 silently drops most nested spec paths (e.g.
	// items.spec.project), so the whole spec is requested.
	"items.spec",
	"items.status.sync",
	"items.status.health",
	"items.status.operationState",
	"items.status.reconciledAt",
	"items.status.conditions",
	"items.status.summary",
}

// watchFields mirrors AppListFields for the watch stream.
func watchFields() []string {
	out := []string{"result.type"}
	for _, f := range AppListFields {
		if strings.HasPrefix(f, "items.") {
			out = append(out, "result.application."+strings.TrimPrefix(f, "items."))
		}
	}
	return out
}

// Options configure a Client.
type Options struct {
	Server          string
	Token           string
	Insecure        bool
	GRPCWebRootPath string
	Headers         map[string]string
	Timeout         time.Duration
	HTTPClient      *http.Client
}

// Client talks to the Argo CD REST API.
type Client struct {
	base       *url.URL
	mu         sync.RWMutex
	token      string
	headers    map[string]string
	http       *http.Client // for regular requests (with timeout)
	streamHTTP *http.Client // for streaming requests (no timeout)
}

// APIError is returned for non 2xx responses.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("argocd: HTTP %d", e.Status)
	}
	return fmt.Sprintf("argocd: %s (HTTP %d)", e.Message, e.Status)
}

// IsUnauthorized reports whether err is an authentication error.
func IsUnauthorized(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && (ae.Status == http.StatusUnauthorized)
}

// IsNotFound reports whether err is a 404 error.
func IsNotFound(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// NormalizeServer turns "host:port" or a URL into a base URL.
func NormalizeServer(server string) (*url.URL, error) {
	s := strings.TrimSpace(server)
	if s == "" {
		return nil, errors.New("server address is empty")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil, err
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	return u, nil
}

// New creates a client.
func New(o Options) (*Client, error) {
	u, err := NormalizeServer(o.Server)
	if err != nil {
		return nil, err
	}
	if o.GRPCWebRootPath != "" {
		u.Path = u.Path + "/" + strings.Trim(o.GRPCWebRootPath, "/")
	}
	c := &Client{base: u, token: o.Token, headers: o.Headers}
	if o.HTTPClient != nil {
		c.http = o.HTTPClient
		c.streamHTTP = o.HTTPClient
		return c, nil
	}
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: o.Insecure}, //nolint:gosec // user opt-in
	}
	timeout := o.Timeout
	if timeout == 0 {
		timeout = 60 * time.Second
	}
	c.http = &http.Client{Transport: tr, Timeout: timeout}
	c.streamHTTP = &http.Client{Transport: tr}
	return c, nil
}

// HTTPClient returns the underlying HTTP client (used for OIDC discovery).
func (c *Client) HTTPClient() *http.Client { return c.http }

// BaseURL returns the server base URL.
func (c *Client) BaseURL() string { return c.base.String() }

// SetToken replaces the bearer token.
func (c *Client) SetToken(t string) {
	c.mu.Lock()
	c.token = t
	c.mu.Unlock()
}

// Token returns the current bearer token.
func (c *Client) Token() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.token
}

func (c *Client) newRequest(ctx context.Context, method, path string, q url.Values, body interface{}) (*http.Request, error) {
	u := *c.base
	u.Path = c.base.Path + path
	if q != nil {
		u.RawQuery = q.Encode()
	}
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "argutui")
	if t := c.Token(); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	return req, nil
}

func decodeError(resp *http.Response) error {
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	msg := strings.TrimSpace(string(b))
	var e struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(b, &e) == nil {
		if e.Message != "" {
			msg = e.Message
		} else if e.Error != "" {
			msg = e.Error
		}
	}
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return &APIError{Status: resp.StatusCode, Message: msg}
}

func (c *Client) do(ctx context.Context, method, path string, q url.Values, body, out interface{}) error {
	req, err := c.newRequest(ctx, method, path, q, body)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return decodeError(resp)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func appPath(name string, suffix string) string {
	return "/api/v1/applications/" + url.PathEscape(name) + suffix
}

func nsQuery(appNs string) url.Values {
	q := url.Values{}
	if appNs != "" {
		q.Set("appNamespace", appNs)
	}
	return q
}

// ---- Applications ----------------------------------------------------------

// ListApplications lists applications using a reduced field set.
func (c *Client) ListApplications(ctx context.Context, selector string) (*ApplicationList, error) {
	q := url.Values{}
	q.Set("fields", strings.Join(AppListFields, ","))
	if selector != "" {
		q.Set("selector", selector)
	}
	var out ApplicationList
	if err := c.do(ctx, http.MethodGet, "/api/v1/applications", q, nil, &out); err != nil {
		return nil, err
	}
	if projectionLostData(out.Items) {
		// The server ignored part of the projection: fall back to full objects.
		q.Del("fields")
		out = ApplicationList{}
		if err := c.do(ctx, http.MethodGet, "/api/v1/applications", q, nil, &out); err != nil {
			return nil, err
		}
		for i := range out.Items {
			out.Items[i].Status.Resources, out.Items[i].Status.History = nil, nil
		}
	}
	return &out, nil
}

// projectionLostData reports whether fields every application has (project,
// sync status) are missing, which means the server dropped requested paths.
func projectionLostData(items []Application) bool {
	for i := range items {
		if items[i].Spec.Project == "" || items[i].Status.Sync.Status == "" {
			return true
		}
	}
	return false
}

// GetApplication returns the full application. refresh may be "", "normal" or "hard".
func (c *Client) GetApplication(ctx context.Context, name, appNs, refresh string) (*Application, error) {
	q := nsQuery(appNs)
	if refresh != "" {
		q.Set("refresh", refresh)
	}
	var out Application
	if err := c.do(ctx, http.MethodGet, appPath(name, ""), q, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ResourceTree returns the application resource tree.
func (c *Client) ResourceTree(ctx context.Context, name, appNs string) (*ApplicationTree, error) {
	var out ApplicationTree
	if err := c.do(ctx, http.MethodGet, appPath(name, "/resource-tree"), nsQuery(appNs), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ManagedResources returns managed resources, optionally filtered to one resource.
func (c *Client) ManagedResources(ctx context.Context, name, appNs string, filter *ResourceRef) ([]ManagedResource, error) {
	q := nsQuery(appNs)
	if filter != nil {
		q.Set("group", filter.Group)
		q.Set("kind", filter.Kind)
		q.Set("namespace", filter.Namespace)
		q.Set("name", filter.Name)
	}
	var out ManagedResourcesResponse
	if err := c.do(ctx, http.MethodGet, appPath(name, "/managed-resources"), q, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

func resourceQuery(appNs string, r ResourceRef) url.Values {
	q := nsQuery(appNs)
	q.Set("namespace", r.Namespace)
	q.Set("resourceName", r.Name)
	q.Set("version", r.Version)
	q.Set("group", r.Group)
	q.Set("kind", r.Kind)
	return q
}

// GetResource returns the live manifest (JSON) of a resource.
func (c *Client) GetResource(ctx context.Context, app, appNs string, r ResourceRef) (string, error) {
	var out struct {
		Manifest string `json:"manifest"`
	}
	if err := c.do(ctx, http.MethodGet, appPath(app, "/resource"), resourceQuery(appNs, r), nil, &out); err != nil {
		return "", err
	}
	return out.Manifest, nil
}

// DeleteResource deletes a single resource of an application.
func (c *Client) DeleteResource(ctx context.Context, app, appNs string, r ResourceRef, force, orphan bool) error {
	q := resourceQuery(appNs, r)
	q.Set("force", strconv.FormatBool(force))
	q.Set("orphan", strconv.FormatBool(orphan))
	return c.do(ctx, http.MethodDelete, appPath(app, "/resource"), q, nil, nil)
}

// ResourceActions lists available resource actions (e.g. restart).
func (c *Client) ResourceActions(ctx context.Context, app, appNs string, r ResourceRef) ([]ResourceAction, error) {
	var out struct {
		Actions []ResourceAction `json:"actions"`
	}
	if err := c.do(ctx, http.MethodGet, appPath(app, "/resource/actions"), resourceQuery(appNs, r), nil, &out); err != nil {
		return nil, err
	}
	return out.Actions, nil
}

// RunResourceAction executes a resource action.
func (c *Client) RunResourceAction(ctx context.Context, app, appNs string, r ResourceRef, action string) error {
	return c.do(ctx, http.MethodPost, appPath(app, "/resource/actions"), resourceQuery(appNs, r), action, nil)
}

// Events returns Kubernetes events of an application or one of its resources.
func (c *Client) Events(ctx context.Context, app, appNs string, r *ResourceRef) ([]Event, error) {
	q := nsQuery(appNs)
	if r != nil {
		q.Set("resourceNamespace", r.Namespace)
		q.Set("resourceName", r.Name)
		q.Set("resourceUID", r.UID)
	}
	var out EventList
	if err := c.do(ctx, http.MethodGet, appPath(app, "/events"), q, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// Sync triggers a sync operation.
func (c *Client) Sync(ctx context.Context, name, appNs string, o SyncOptions) error {
	body := map[string]interface{}{
		"name":   name,
		"prune":  o.Prune,
		"dryRun": o.DryRun,
	}
	if appNs != "" {
		body["appNamespace"] = appNs
	}
	if o.Revision != "" {
		body["revision"] = o.Revision
	}
	if o.ApplyOnly {
		body["strategy"] = map[string]interface{}{"apply": map[string]bool{"force": o.Force}}
	} else if o.Force {
		body["strategy"] = map[string]interface{}{"hook": map[string]interface{}{"force": true}}
	}
	if len(o.Resources) > 0 {
		res := make([]map[string]string, 0, len(o.Resources))
		for _, r := range o.Resources {
			res = append(res, map[string]string{"group": r.Group, "kind": r.Kind, "name": r.Name, "namespace": r.Namespace})
		}
		body["resources"] = res
	}
	if len(o.SyncOptions) > 0 {
		body["syncOptions"] = map[string]interface{}{"items": o.SyncOptions}
	}
	return c.do(ctx, http.MethodPost, appPath(name, "/sync"), nil, body, nil)
}

// Refresh requests a normal or hard refresh.
func (c *Client) Refresh(ctx context.Context, name, appNs string, hard bool) error {
	t := "normal"
	if hard {
		t = "hard"
	}
	q := nsQuery(appNs)
	q.Set("refresh", t)
	// Only a tiny part of the response is needed; discard the body.
	return c.do(ctx, http.MethodGet, appPath(name, ""), q, nil, nil)
}

// TerminateOperation stops the running operation.
func (c *Client) TerminateOperation(ctx context.Context, name, appNs string) error {
	return c.do(ctx, http.MethodDelete, appPath(name, "/operation"), nsQuery(appNs), nil, nil)
}

// Rollback rolls back to the given history id.
func (c *Client) Rollback(ctx context.Context, name, appNs string, id int64, prune, dryRun bool) error {
	body := map[string]interface{}{"name": name, "id": id, "prune": prune, "dryRun": dryRun}
	if appNs != "" {
		body["appNamespace"] = appNs
	}
	return c.do(ctx, http.MethodPost, appPath(name, "/rollback"), nil, body, nil)
}

// DeleteApplication deletes an application. propagation: "foreground", "background" or "" (non-cascading when cascade=false).
func (c *Client) DeleteApplication(ctx context.Context, name, appNs string, cascade bool, propagation string) error {
	q := nsQuery(appNs)
	q.Set("cascade", strconv.FormatBool(cascade))
	if propagation != "" {
		q.Set("propagationPolicy", propagation)
	}
	return c.do(ctx, http.MethodDelete, appPath(name, ""), q, nil, nil)
}

// SetAutoSync enables or disables automated sync by patching the spec.
func (c *Client) SetAutoSync(ctx context.Context, name, appNs string, enabled bool) error {
	var patch string
	if enabled {
		patch = `{"spec":{"syncPolicy":{"automated":{}}}}`
	} else {
		patch = `{"spec":{"syncPolicy":{"automated":null}}}`
	}
	body := map[string]interface{}{"name": name, "patch": patch, "patchType": "merge"}
	if appNs != "" {
		body["appNamespace"] = appNs
	}
	return c.do(ctx, http.MethodPatch, appPath(name, ""), nil, body, nil)
}

// ---- Other resources -------------------------------------------------------

// ListProjects lists AppProjects.
func (c *Client) ListProjects(ctx context.Context) ([]Project, error) {
	var out struct {
		Items []Project `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/projects", nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// ListClusters lists clusters.
func (c *Client) ListClusters(ctx context.Context) ([]Cluster, error) {
	var out struct {
		Items []Cluster `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/clusters", nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// ListRepositories lists repositories.
func (c *Client) ListRepositories(ctx context.Context) ([]Repository, error) {
	var out struct {
		Items []Repository `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/repositories", nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

// UserInfo returns information about the current user.
func (c *Client) UserInfo(ctx context.Context) (*UserInfo, error) {
	var out UserInfo
	if err := c.do(ctx, http.MethodGet, "/api/v1/session/userinfo", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Version returns the server version.
func (c *Client) Version(ctx context.Context) (string, error) {
	var out VersionInfo
	if err := c.do(ctx, http.MethodGet, "/api/version", nil, nil, &out); err != nil {
		return "", err
	}
	return out.Version, nil
}

// Settings returns the public server settings.
func (c *Client) Settings(ctx context.Context) (*Settings, error) {
	var out Settings
	if err := c.do(ctx, http.MethodGet, "/api/v1/settings", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateSession logs in with username/password and returns a token.
func (c *Client) CreateSession(ctx context.Context, username, password string) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	body := map[string]string{"username": username, "password": password}
	if err := c.do(ctx, http.MethodPost, "/api/v1/session", nil, body, &out); err != nil {
		return "", err
	}
	return out.Token, nil
}

// ---- Streaming -------------------------------------------------------------

// stream opens a streaming endpoint and calls fn for every "result" object.
func (c *Client) stream(ctx context.Context, path string, q url.Values, fn func(json.RawMessage) error) error {
	req, err := c.newRequest(ctx, http.MethodGet, path, q, nil)
	if err != nil {
		return err
	}
	resp, err := c.streamHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return decodeError(resp)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 256<<10), 64<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		// Server-sent events framing ("data: {...}") is also accepted.
		line = bytes.TrimPrefix(line, []byte("data:"))
		var env struct {
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message  string `json:"message"`
				HTTPCode int    `json:"http_code"`
			} `json:"error"`
		}
		if err := json.Unmarshal(line, &env); err != nil {
			continue
		}
		if env.Error != nil {
			return &APIError{Status: env.Error.HTTPCode, Message: env.Error.Message}
		}
		if len(env.Result) == 0 {
			continue
		}
		if err := fn(env.Result); err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return err
	}
	return ctx.Err()
}

// WatchApplications streams application changes after resourceVersion. If
// name is set, only that application is watched (with full fields).
func (c *Client) WatchApplications(ctx context.Context, resourceVersion, name, appNs string, fn func(ApplicationWatchEvent)) error {
	q := url.Values{}
	if resourceVersion != "" {
		q.Set("resourceVersion", resourceVersion)
	}
	if name != "" {
		q.Set("name", name)
		if appNs != "" {
			q.Set("appNamespace", appNs)
		}
	} else {
		q.Set("fields", strings.Join(watchFields(), ","))
	}
	return c.stream(ctx, "/api/v1/stream/applications", q, func(raw json.RawMessage) error {
		var ev ApplicationWatchEvent
		if err := json.Unmarshal(raw, &ev); err != nil {
			return nil
		}
		fn(ev)
		return nil
	})
}

// WatchResourceTree streams resource tree updates of an application.
func (c *Client) WatchResourceTree(ctx context.Context, name, appNs string, fn func(*ApplicationTree)) error {
	return c.stream(ctx, "/api/v1/stream/applications/"+url.PathEscape(name)+"/resource-tree", nsQuery(appNs), func(raw json.RawMessage) error {
		var t ApplicationTree
		if err := json.Unmarshal(raw, &t); err != nil {
			return nil
		}
		fn(&t)
		return nil
	})
}

// LogOptions configure PodLogs.
type LogOptions struct {
	Namespace    string
	PodName      string
	Container    string
	Kind         string
	Group        string
	ResourceName string
	TailLines    int64
	SinceSeconds int64
	Follow       bool
	Previous     bool
}

// PodLogs streams container logs.
func (c *Client) PodLogs(ctx context.Context, app, appNs string, o LogOptions, fn func(LogEntry)) error {
	q := nsQuery(appNs)
	q.Set("namespace", o.Namespace)
	if o.PodName != "" {
		q.Set("podName", o.PodName)
	}
	if o.Kind != "" {
		q.Set("kind", o.Kind)
		q.Set("group", o.Group)
		q.Set("resourceName", o.ResourceName)
	}
	if o.Container != "" {
		q.Set("container", o.Container)
	}
	if o.TailLines > 0 {
		q.Set("tailLines", strconv.FormatInt(o.TailLines, 10))
	}
	if o.SinceSeconds > 0 {
		q.Set("sinceSeconds", strconv.FormatInt(o.SinceSeconds, 10))
	}
	q.Set("follow", strconv.FormatBool(o.Follow))
	q.Set("previous", strconv.FormatBool(o.Previous))
	err := c.stream(ctx, appPath(app, "/logs"), q, func(raw json.RawMessage) error {
		var e LogEntry
		if err := json.Unmarshal(raw, &e); err != nil {
			return nil
		}
		if e.Last {
			return io.EOF
		}
		fn(e)
		return nil
	})
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// ApplicationSet is a reduced ApplicationSet object.
type ApplicationSet struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     struct {
		Generators []map[string]json.RawMessage `json:"generators"`
	} `json:"spec"`
	Status struct {
		Conditions []struct {
			Type    string `json:"type"`
			Status  string `json:"status"`
			Message string `json:"message"`
		} `json:"conditions"`
	} `json:"status"`
}

// ListApplicationSets lists ApplicationSets.
func (c *Client) ListApplicationSets(ctx context.Context) ([]ApplicationSet, error) {
	var out struct {
		Items []ApplicationSet `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/v1/applicationsets", nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}
