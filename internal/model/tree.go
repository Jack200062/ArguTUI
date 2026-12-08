package model

import (
	"sort"
	"strings"
	"time"

	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
)

// ResNode is a resource in the application tree.
type ResNode struct {
	Ref       argocd.ResourceRef
	Health    string
	HealthMsg string
	Sync      string // "" for non managed (child) resources
	Managed   bool
	Hook      bool
	Prune     bool
	Info      []argocd.InfoItem
	Images    []string
	CreatedAt *time.Time
	Orphaned  bool
	Children  []*ResNode
	Parent    *ResNode
	Depth     int
	key       string
	search    string
}

// Key returns the identity key.
func (n *ResNode) Key() string { return n.key }

// SearchText implements Fielder.
func (n *ResNode) SearchText() string { return n.search }

// FieldValues implements Fielder.
func (n *ResNode) FieldValues(f string) []string {
	lc := strings.ToLower
	switch f {
	case "health":
		return []string{lc(n.Health)}
	case "sync":
		return []string{lc(n.Sync)}
	case "namespace":
		return []string{lc(n.Ref.Namespace)}
	case "kind":
		return []string{lc(n.Ref.Kind)}
	case "name":
		return []string{lc(n.Ref.Name)}
	case "image":
		return lowerAll(n.Images)
	}
	return nil
}

// HasProblems reports pod level issues hidden behind a healthy status, such
// as restarts or waiting containers.
func (n *ResNode) HasProblems() bool {
	for _, i := range n.Info {
		switch i.Name {
		case "Restart Count":
			if i.Value != "0" && i.Value != "" {
				return true
			}
		case "Status Reason":
			switch i.Value {
			case "Running", "Completed", "Succeeded", "":
			default:
				return true
			}
		}
	}
	return false
}

// InfoString renders the node info items compactly (e.g. pod status).
func (n *ResNode) InfoString() string {
	if len(n.Info) == 0 {
		return ""
	}
	parts := make([]string, 0, len(n.Info))
	for _, i := range n.Info {
		if strings.HasPrefix(i.Name, "Node") || i.Value == "" {
			continue
		}
		parts = append(parts, i.Name+"="+i.Value)
	}
	return strings.Join(parts, " ")
}

// Tree is the resource tree of an application.
type Tree struct {
	Roots []*ResNode
	All   []*ResNode
	// sorted is All in display order for the flat list mode.
	sorted []*ResNode
	byKey  map[string]*ResNode
}

// Get returns a node by key.
func (t *Tree) Get(key string) *ResNode { return t.byKey[key] }

var kindOrder = map[string]int{
	"Namespace": 0, "CustomResourceDefinition": 1, "ServiceAccount": 2, "ClusterRole": 3, "ClusterRoleBinding": 4,
	"Role": 5, "RoleBinding": 6, "ConfigMap": 7, "Secret": 8, "PersistentVolumeClaim": 9,
	"Service": 10, "Deployment": 11, "StatefulSet": 12, "DaemonSet": 13, "ReplicaSet": 14, "Job": 15,
	"CronJob": 16, "Pod": 17, "Ingress": 18, "Endpoints": 19, "EndpointSlice": 20,
}

// BuildTree combines the resource tree and the managed resource statuses.
func BuildTree(tree *argocd.ApplicationTree, statuses []argocd.ResourceStatus) *Tree {
	t := &Tree{byKey: map[string]*ResNode{}}
	byUID := map[string]*ResNode{}
	mk := func(rn *argocd.ResourceNode, orphaned bool) {
		n := &ResNode{Ref: rn.ResourceRef, Info: rn.Info, Images: rn.Images, CreatedAt: rn.CreatedAt, Orphaned: orphaned}
		if rn.Health != nil {
			n.Health, n.HealthMsg = rn.Health.Status, rn.Health.Message
		}
		n.key = rn.ResourceRef.Key()
		if _, dup := t.byKey[n.key]; dup {
			n.key += "/" + rn.UID
		}
		t.byKey[n.key] = n
		if rn.UID != "" {
			byUID[rn.UID] = n
		}
		t.All = append(t.All, n)
	}
	if tree != nil {
		for i := range tree.Nodes {
			mk(&tree.Nodes[i], false)
		}
		for i := range tree.OrphanedNodes {
			mk(&tree.OrphanedNodes[i], true)
		}
	}
	for _, st := range statuses {
		ref := argocd.ResourceRef{Group: st.Group, Version: st.Version, Kind: st.Kind, Namespace: st.Namespace, Name: st.Name}
		n := t.byKey[ref.Key()]
		if n == nil {
			n = &ResNode{Ref: ref, key: ref.Key(), Health: argocd.HealthMissing}
			t.byKey[n.key] = n
			t.All = append(t.All, n)
		}
		n.Managed, n.Sync, n.Hook, n.Prune = true, st.Status, st.Hook, st.RequiresPruning
		if st.Health != nil && n.Health == "" {
			n.Health = st.Health.Status
		}
	}
	// link parents
	var nodesWithParents = map[*ResNode][]argocd.ResourceRef{}
	if tree != nil {
		all := append(append([]argocd.ResourceNode{}, tree.Nodes...), tree.OrphanedNodes...)
		for i := range all {
			if len(all[i].ParentRefs) == 0 {
				continue
			}
			n := byUID[all[i].UID]
			if n == nil {
				n = t.byKey[all[i].ResourceRef.Key()]
			}
			if n != nil {
				nodesWithParents[n] = all[i].ParentRefs
			}
		}
	}
	for _, n := range t.All {
		var parent *ResNode
		for _, pr := range nodesWithParents[n] {
			if pr.UID != "" {
				parent = byUID[pr.UID]
			}
			if parent == nil {
				parent = t.byKey[pr.Key()]
			}
			if parent != nil && parent != n {
				break
			}
		}
		if parent != nil && parent != n && !isAncestor(n, parent) {
			n.Parent = parent
			parent.Children = append(parent.Children, n)
		} else {
			t.Roots = append(t.Roots, n)
		}
	}
	for _, n := range t.All {
		var b strings.Builder
		b.WriteString(strings.ToLower(n.Ref.Kind))
		b.WriteByte(' ')
		b.WriteString(strings.ToLower(n.Ref.Name))
		b.WriteByte(' ')
		b.WriteString(strings.ToLower(n.Ref.Namespace))
		n.search = b.String()
		sortNodes(n.Children)
	}
	sortNodes(t.Roots)
	t.sorted = append([]*ResNode(nil), t.All...)
	sortNodes(t.sorted)
	var setDepth func(ns []*ResNode, d int)
	setDepth = func(ns []*ResNode, d int) {
		for _, n := range ns {
			n.Depth = d
			setDepth(n.Children, d+1)
		}
	}
	setDepth(t.Roots, 0)
	return t
}

func isAncestor(n, of *ResNode) bool {
	for p := of; p != nil; p = p.Parent {
		if p == n {
			return true
		}
	}
	return false
}

func sortNodes(ns []*ResNode) {
	sort.SliceStable(ns, func(i, j int) bool { return nodeLess(ns[i], ns[j]) })
}

func nodeLess(a, b *ResNode) bool {
	ka, oka := kindOrder[a.Ref.Kind]
	kb, okb := kindOrder[b.Ref.Kind]
	if !oka {
		ka = 100
	}
	if !okb {
		kb = 100
	}
	if ka != kb {
		return ka < kb
	}
	if a.Ref.Kind != b.Ref.Kind {
		return a.Ref.Kind < b.Ref.Kind
	}
	if a.Ref.Namespace != b.Ref.Namespace {
		return a.Ref.Namespace < b.Ref.Namespace
	}
	return NaturalLess(a.Ref.Name, b.Ref.Name)
}

// Row is a flattened, visible tree row.
type Row struct {
	Node     *ResNode
	Prefix   string // tree drawing prefix
	Expanded bool
}

// FlattenOptions control tree flattening.
type FlattenOptions struct {
	Expanded        map[string]bool // explicit expand state; missing = DefaultExpanded
	DefaultExpanded bool
	Query           Query
	Flat            bool // list mode without hierarchy
	ShowOrphaned    bool
}

// Flatten returns the visible rows. With a filter query, matching nodes are
// shown together with their ancestors regardless of the collapse state.
func (t *Tree) Flatten(o FlattenOptions) []Row {
	rows := make([]Row, 0, len(t.All))
	visible := func(n *ResNode) bool { return o.ShowOrphaned || !n.Orphaned }
	if o.Flat {
		for _, n := range t.sorted {
			if visible(n) && (o.Query.Empty() || o.Query.Match(n)) {
				rows = append(rows, Row{Node: n})
			}
		}
		return rows
	}
	var keep map[*ResNode]bool
	if !o.Query.Empty() {
		keep = map[*ResNode]bool{}
		for _, n := range t.All {
			if visible(n) && o.Query.Match(n) {
				for p := n; p != nil && !keep[p]; p = p.Parent {
					keep[p] = true
				}
			}
		}
	}
	var walk func(ns []*ResNode, prefix string)
	walk = func(ns []*ResNode, prefix string) {
		// count visible siblings to draw the last-branch glyph
		vis := ns[:0:0]
		for _, n := range ns {
			if !visible(n) || (keep != nil && !keep[n]) {
				continue
			}
			vis = append(vis, n)
		}
		for i, n := range vis {
			last := i == len(vis)-1
			glyph := "├─"
			next := prefix + "│ "
			if last {
				glyph = "└─"
				next = prefix + "  "
			}
			if n.Depth == 0 {
				glyph, next = "", ""
			}
			exp, ok := o.Expanded[n.key]
			if !ok {
				exp = o.DefaultExpanded
			}
			if keep != nil {
				exp = false
				for _, c := range n.Children {
					if keep[c] {
						exp = true
						break
					}
				}
			}
			rows = append(rows, Row{Node: n, Prefix: prefix + glyph, Expanded: exp})
			if exp && len(n.Children) > 0 {
				walk(n.Children, next)
			}
		}
	}
	walk(t.Roots, "")
	return rows
}

// Counts returns health/sync counts across all nodes.
func (t *Tree) Counts() (health map[string]int, outOfSync int) {
	health = map[string]int{}
	for _, n := range t.All {
		if n.Health != "" {
			health[n.Health]++
		}
		if n.Sync == argocd.SyncOutOfSync {
			outOfSync++
		}
	}
	return
}
