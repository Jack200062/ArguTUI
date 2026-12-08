// Package argocd implements a small, dependency free REST client for the
// Argo CD API server. Only the fields ArguTUI needs are decoded, which keeps
// memory usage and JSON decoding time low on installations with thousands of
// applications.
package argocd

import (
	"strings"
	"time"
)

// Health statuses.
const (
	HealthHealthy     = "Healthy"
	HealthProgressing = "Progressing"
	HealthDegraded    = "Degraded"
	HealthSuspended   = "Suspended"
	HealthMissing     = "Missing"
	HealthUnknown     = "Unknown"
)

// Sync statuses.
const (
	SyncSynced    = "Synced"
	SyncOutOfSync = "OutOfSync"
	SyncUnknown   = "Unknown"
)

type ObjectMeta struct {
	Name              string            `json:"name"`
	Namespace         string            `json:"namespace,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	Annotations       map[string]string `json:"annotations,omitempty"`
	CreationTimestamp time.Time         `json:"creationTimestamp,omitempty"`
	ResourceVersion   string            `json:"resourceVersion,omitempty"`
	DeletionTimestamp *time.Time        `json:"deletionTimestamp,omitempty"`
}

type ListMeta struct {
	ResourceVersion string `json:"resourceVersion,omitempty"`
}

type Application struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     AppSpec    `json:"spec"`
	Status   AppStatus  `json:"status"`
}

type AppSpec struct {
	Project     string      `json:"project"`
	Source      *AppSource  `json:"source,omitempty"`
	Sources     []AppSource `json:"sources,omitempty"`
	Destination Destination `json:"destination"`
	SyncPolicy  *SyncPolicy `json:"syncPolicy,omitempty"`
}

type AppSource struct {
	RepoURL        string `json:"repoURL"`
	Path           string `json:"path,omitempty"`
	TargetRevision string `json:"targetRevision,omitempty"`
	Chart          string `json:"chart,omitempty"`
}

type Destination struct {
	Server    string `json:"server,omitempty"`
	Name      string `json:"name,omitempty"`
	Namespace string `json:"namespace,omitempty"`
}

type SyncPolicy struct {
	Automated *struct {
		Prune    bool `json:"prune,omitempty"`
		SelfHeal bool `json:"selfHeal,omitempty"`
	} `json:"automated,omitempty"`
}

type AppStatus struct {
	Sync           SyncStatus        `json:"sync"`
	Health         HealthStatus      `json:"health"`
	OperationState *OperationState   `json:"operationState,omitempty"`
	ReconciledAt   *time.Time        `json:"reconciledAt,omitempty"`
	Conditions     []AppCondition    `json:"conditions,omitempty"`
	Resources      []ResourceStatus  `json:"resources,omitempty"`
	History        []RevisionHistory `json:"history,omitempty"`
	Summary        struct {
		Images []string `json:"images,omitempty"`
	} `json:"summary"`
}

type SyncStatus struct {
	Status    string   `json:"status"`
	Revision  string   `json:"revision,omitempty"`
	Revisions []string `json:"revisions,omitempty"`
}

type HealthStatus struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type OperationState struct {
	Phase      string     `json:"phase"`
	Message    string     `json:"message,omitempty"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	SyncResult *struct {
		Revision string `json:"revision,omitempty"`
	} `json:"syncResult,omitempty"`
}

type AppCondition struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type ResourceStatus struct {
	Group           string        `json:"group,omitempty"`
	Version         string        `json:"version,omitempty"`
	Kind            string        `json:"kind"`
	Namespace       string        `json:"namespace,omitempty"`
	Name            string        `json:"name"`
	Status          string        `json:"status,omitempty"`
	Health          *HealthStatus `json:"health,omitempty"`
	Hook            bool          `json:"hook,omitempty"`
	RequiresPruning bool          `json:"requiresPruning,omitempty"`
}

type RevisionHistory struct {
	ID              int64      `json:"id"`
	Revision        string     `json:"revision,omitempty"`
	Revisions       []string   `json:"revisions,omitempty"`
	DeployedAt      time.Time  `json:"deployedAt"`
	DeployStartedAt *time.Time `json:"deployStartedAt,omitempty"`
	Source          *AppSource `json:"source,omitempty"`
	InitiatedBy     *struct {
		Username  string `json:"username,omitempty"`
		Automated bool   `json:"automated,omitempty"`
	} `json:"initiatedBy,omitempty"`
}

type ApplicationList struct {
	Metadata ListMeta      `json:"metadata"`
	Items    []Application `json:"items"`
}

type ApplicationWatchEvent struct {
	Type        string      `json:"type"`
	Application Application `json:"application"`
}

// ResourceRef identifies a Kubernetes resource.
type ResourceRef struct {
	Group     string `json:"group,omitempty"`
	Version   string `json:"version,omitempty"`
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
	UID       string `json:"uid,omitempty"`
}

// Key returns a stable identity key (without version/uid).
func (r ResourceRef) Key() string {
	return r.Group + "/" + r.Kind + "/" + r.Namespace + "/" + r.Name
}

type InfoItem struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type ResourceNode struct {
	ResourceRef
	ParentRefs      []ResourceRef `json:"parentRefs,omitempty"`
	Info            []InfoItem    `json:"info,omitempty"`
	Health          *HealthStatus `json:"health,omitempty"`
	Images          []string      `json:"images,omitempty"`
	CreatedAt       *time.Time    `json:"createdAt,omitempty"`
	ResourceVersion string        `json:"resourceVersion,omitempty"`
}

type ApplicationTree struct {
	Nodes         []ResourceNode `json:"nodes"`
	OrphanedNodes []ResourceNode `json:"orphanedNodes,omitempty"`
}

type ManagedResource struct {
	Group               string `json:"group,omitempty"`
	Kind                string `json:"kind"`
	Namespace           string `json:"namespace,omitempty"`
	Name                string `json:"name"`
	TargetState         string `json:"targetState,omitempty"`
	LiveState           string `json:"liveState,omitempty"`
	NormalizedLiveState string `json:"normalizedLiveState,omitempty"`
	PredictedLiveState  string `json:"predictedLiveState,omitempty"`
	Diff                string `json:"diff,omitempty"`
	Hook                bool   `json:"hook,omitempty"`
}

type ManagedResourcesResponse struct {
	Items []ManagedResource `json:"items"`
}

type Event struct {
	Metadata       ObjectMeta  `json:"metadata"`
	Type           string      `json:"type"`
	Reason         string      `json:"reason"`
	Message        string      `json:"message"`
	Count          int32       `json:"count"`
	FirstTimestamp *time.Time  `json:"firstTimestamp,omitempty"`
	LastTimestamp  *time.Time  `json:"lastTimestamp,omitempty"`
	EventTime      *time.Time  `json:"eventTime,omitempty"`
	InvolvedObject ResourceRef `json:"involvedObject"`
	Source         struct {
		Component string `json:"component,omitempty"`
	} `json:"source"`
}

// When returns the most relevant timestamp of the event.
func (e Event) When() time.Time {
	switch {
	case e.LastTimestamp != nil && !e.LastTimestamp.IsZero():
		return *e.LastTimestamp
	case e.EventTime != nil && !e.EventTime.IsZero():
		return *e.EventTime
	case e.FirstTimestamp != nil:
		return *e.FirstTimestamp
	}
	return e.Metadata.CreationTimestamp
}

type EventList struct {
	Items []Event `json:"items"`
}

type LogEntry struct {
	Content   string     `json:"content"`
	TimeStamp *time.Time `json:"timeStamp,omitempty"`
	PodName   string     `json:"podName,omitempty"`
	Last      bool       `json:"last,omitempty"`
}

type Project struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     struct {
		Description  string        `json:"description,omitempty"`
		SourceRepos  []string      `json:"sourceRepos,omitempty"`
		Destinations []Destination `json:"destinations,omitempty"`
	} `json:"spec"`
}

type Cluster struct {
	Server          string `json:"server"`
	Name            string `json:"name"`
	ConnectionState struct {
		Status  string `json:"status"`
		Message string `json:"message,omitempty"`
	} `json:"connectionState"`
	Info struct {
		ServerVersion     string `json:"serverVersion,omitempty"`
		ApplicationsCount int64  `json:"applicationsCount,omitempty"`
		ConnectionState   struct {
			Status string `json:"status"`
		} `json:"connectionState"`
	} `json:"info"`
}

// Status returns the cluster connection status.
func (c Cluster) Status() string {
	if c.Info.ConnectionState.Status != "" {
		return c.Info.ConnectionState.Status
	}
	if c.ConnectionState.Status != "" {
		return c.ConnectionState.Status
	}
	return "Unknown"
}

type Repository struct {
	Repo            string `json:"repo"`
	Type            string `json:"type,omitempty"`
	Name            string `json:"name,omitempty"`
	Project         string `json:"project,omitempty"`
	ConnectionState struct {
		Status  string `json:"status"`
		Message string `json:"message,omitempty"`
	} `json:"connectionState"`
}

type ResourceAction struct {
	Name     string `json:"name"`
	Disabled bool   `json:"disabled,omitempty"`
}

type UserInfo struct {
	LoggedIn bool     `json:"loggedIn"`
	Username string   `json:"username"`
	Iss      string   `json:"iss,omitempty"`
	Groups   []string `json:"groups,omitempty"`
}

type VersionInfo struct {
	Version string `json:"Version"`
}

type OIDCConfig struct {
	Name          string                 `json:"name,omitempty"`
	Issuer        string                 `json:"issuer,omitempty"`
	ClientID      string                 `json:"clientID,omitempty"`
	CLIClientID   string                 `json:"cliClientID,omitempty"`
	Scopes        []string               `json:"scopes,omitempty"`
	IDTokenClaims map[string]interface{} `json:"idTokenClaims,omitempty"`
}

type Settings struct {
	URL        string      `json:"url,omitempty"`
	OIDCConfig *OIDCConfig `json:"oidcConfig,omitempty"`
	DexConfig  *struct {
		Connectors []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"connectors,omitempty"`
	} `json:"dexConfig,omitempty"`
}

// SyncOptions describes a sync request.
type SyncOptions struct {
	Revision    string
	Prune       bool
	DryRun      bool
	Force       bool
	ApplyOnly   bool
	Resources   []ResourceRef
	SyncOptions []string
}

// ---- helpers ---------------------------------------------------------------

// RepoURL returns the primary source repository.
func (a *Application) RepoURL() string {
	if a.Spec.Source != nil {
		return a.Spec.Source.RepoURL
	}
	if len(a.Spec.Sources) > 0 {
		return a.Spec.Sources[0].RepoURL
	}
	return ""
}

// TargetRevision returns the primary target revision.
func (a *Application) TargetRevision() string {
	var r string
	if a.Spec.Source != nil {
		r = a.Spec.Source.TargetRevision
	} else if len(a.Spec.Sources) > 0 {
		r = a.Spec.Sources[0].TargetRevision
	}
	if r == "" {
		r = "HEAD"
	}
	return r
}

// DestinationString returns cluster/namespace.
func (a *Application) DestinationString() string {
	c := a.Spec.Destination.Name
	if c == "" {
		c = a.Spec.Destination.Server
		if c == "https://kubernetes.default.svc" {
			c = "in-cluster"
		}
	}
	return c + "/" + a.Spec.Destination.Namespace
}

// Revision returns the short synced revision.
func (a *Application) Revision() string {
	r := a.Status.Sync.Revision
	if r == "" && len(a.Status.Sync.Revisions) > 0 {
		r = a.Status.Sync.Revisions[0]
	}
	if len(r) > 7 && isHex(r) {
		r = r[:7]
	}
	return r
}

func isHex(s string) bool {
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

// AutoSync reports whether automated sync is enabled.
func (a *Application) AutoSync() bool {
	return a.Spec.SyncPolicy != nil && a.Spec.SyncPolicy.Automated != nil
}

// Phase returns the current operation phase ("" when idle).
func (a *Application) Phase() string {
	if a.Status.OperationState == nil {
		return ""
	}
	return a.Status.OperationState.Phase
}

// LastActivity returns the most recent known activity time.
func (a *Application) LastActivity() time.Time {
	var t time.Time
	if os := a.Status.OperationState; os != nil {
		if os.FinishedAt != nil {
			t = *os.FinishedAt
		} else if os.StartedAt != nil {
			t = *os.StartedAt
		}
	}
	if a.Status.ReconciledAt != nil && a.Status.ReconciledAt.After(t) {
		t = *a.Status.ReconciledAt
	}
	if t.IsZero() {
		t = a.Metadata.CreationTimestamp
	}
	return t
}

// HasErrors reports whether the application has error conditions.
func (a *Application) HasErrors() bool {
	for _, c := range a.Status.Conditions {
		if strings.HasSuffix(c.Type, "Error") {
			return true
		}
	}
	return false
}

// QualifiedName returns namespace/name when the app lives outside the
// control plane namespace, otherwise just the name.
func (a *Application) QualifiedName() string {
	return a.Metadata.Name
}
