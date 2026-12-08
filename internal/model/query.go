// Package model contains the UI independent data layer: the application
// store, the filter query language, sorting and the resource tree.
package model

import (
	"strings"
)

// Term is a single filter term.
type Term struct {
	Field  string   // "" means free text
	Values []string // lower-cased, OR-ed
	Negate bool
}

// Query is a parsed filter expression. Terms are AND-ed.
//
// Syntax (space separated terms):
//
//	text            substring match on name, project, namespace, cluster, repo
//	!text           negated substring match
//	field:v1,v2     field matches any of the values (prefix, case-insensitive)
//	!field:v        negated field match
//
// Fields: health (h), sync (s), project (proj, p), namespace (ns), cluster (dest, c),
// repo, label (l) as key=value, phase, auto (true/false), kind (k), name (n).
type Query struct {
	Raw   string
	Terms []Term
}

var fieldAliases = map[string]string{
	"h": "health", "health": "health",
	"s": "sync", "sync": "sync",
	"p": "project", "proj": "project", "project": "project",
	"ns": "namespace", "namespace": "namespace",
	"c": "cluster", "dest": "cluster", "cluster": "cluster",
	"repo": "repo", "r": "repo",
	"l": "label", "label": "label",
	"phase": "phase", "op": "phase",
	"auto": "auto", "autosync": "auto",
	"k": "kind", "kind": "kind",
	"n": "name", "name": "name",
	"img": "image", "image": "image",
}

// ParseQuery parses a filter expression.
func ParseQuery(s string) Query {
	q := Query{Raw: s}
	for _, tok := range strings.Fields(s) {
		t := Term{}
		if strings.HasPrefix(tok, "!") && len(tok) > 1 {
			t.Negate = true
			tok = tok[1:]
		}
		if i := strings.IndexByte(tok, ':'); i > 0 {
			if f, ok := fieldAliases[strings.ToLower(tok[:i])]; ok {
				t.Field = f
				tok = tok[i+1:]
			}
		}
		for _, v := range strings.Split(tok, ",") {
			if v = strings.ToLower(strings.TrimSpace(v)); v != "" {
				t.Values = append(t.Values, v)
			}
		}
		if len(t.Values) == 0 {
			continue
		}
		q.Terms = append(q.Terms, t)
	}
	return q
}

// Empty reports whether the query matches everything.
func (q Query) Empty() bool { return len(q.Terms) == 0 }

// Fielder resolves fields of an item for matching.
type Fielder interface {
	// SearchText returns the lower-cased text used for free text terms.
	SearchText() string
	// FieldValues returns lower-cased values for a field (nil = unsupported field).
	FieldValues(field string) []string
}

// Match reports whether the item matches all terms.
func (q Query) Match(it Fielder) bool {
	for i := range q.Terms {
		if q.Terms[i].match(it) == q.Terms[i].Negate {
			return false
		}
	}
	return true
}

func (t *Term) match(it Fielder) bool {
	if t.Field == "" {
		txt := it.SearchText()
		for _, v := range t.Values {
			if strings.Contains(txt, v) {
				return true
			}
		}
		return false
	}
	vals := it.FieldValues(t.Field)
	for _, v := range t.Values {
		for _, fv := range vals {
			if t.Field == "label" {
				if labelMatch(fv, v) {
					return true
				}
				continue
			}
			if strings.HasPrefix(fv, v) {
				return true
			}
		}
	}
	return false
}

// labelMatch matches "key=value" against selector "key" or "key=value".
func labelMatch(label, sel string) bool {
	if !strings.Contains(sel, "=") {
		k, _, _ := strings.Cut(label, "=")
		return k == sel
	}
	return label == sel
}
