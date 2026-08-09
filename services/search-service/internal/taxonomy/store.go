// Package taxonomy holds the category tree and per-category attribute
// schemas in memory, populated from taxonomy.changed events. It answers the
// questions the consumer and the search API need: which index a category
// routes to (its root), and how to type an attribute value.
package taxonomy

import (
	"sort"
	"sync"
)

// AttrType mirrors the canonical schema types.
type AttrType string

const (
	TypeNumber  AttrType = "number"
	TypeString  AttrType = "string"
	TypeBoolean AttrType = "boolean"
)

// AttrDef is one attribute definition of a category.
type AttrDef struct {
	Key        string
	Label      string
	Type       AttrType
	Required   bool
	Searchable bool
}

// Category is one node of the tree as carried by the taxonomy event.
type Category struct {
	ID         string
	Name       string
	ParentID   *string
	Attributes []AttrDef
}

// Store is a concurrency-safe snapshot of the taxonomy. It is rebuilt
// wholesale on every taxonomy.changed event (snapshot semantics).
type Store struct {
	mu sync.RWMutex

	// categoryID → root category id
	root map[string]string
	// categoryID → resolved (inherited) attribute schema, deepest wins
	schema map[string][]AttrDef
	// root id → searchable attribute keys in that subtree (deduped, sorted)
	searchable map[string][]string
	// root id → all attribute keys in the subtree (incl. non-searchable)
	allKeys map[string][]string
	// root ids, sorted (stable index ordering)
	roots []string
}

func NewStore() *Store {
	return &Store{
		root:       map[string]string{},
		schema:     map[string][]AttrDef{},
		searchable: map[string][]string{},
		allKeys:    map[string][]string{},
	}
}

// Apply replaces the whole taxonomy snapshot.
func (s *Store) Apply(cats []Category) {
	// Build the tree.
	children := map[string][]string{}
	byID := map[string]Category{}
	for _, c := range cats {
		byID[c.ID] = c
		if c.ParentID != nil {
			children[*c.ParentID] = append(children[*c.ParentID], c.ID)
		}
	}

	// Roots: categories without a parent.
	var roots []string
	for id, c := range byID {
		if c.ParentID == nil {
			roots = append(roots, id)
		}
	}
	sort.Strings(roots)

	newRoot := map[string]string{}
	newSchema := map[string][]AttrDef{}
	newSearchable := map[string][]string{}
	newAllKeys := map[string][]string{}

	// Resolve each root's subtree.
	for _, rootID := range roots {
		var subtree []string
		var walk func(id string)
		walk = func(id string) {
			subtree = append(subtree, id)
			for _, ch := range children[id] {
				walk(ch)
			}
		}
		walk(rootID)

		// Resolve schema per category: child attrs override ancestors by key.
		var resolve func(id string, inherited map[string]AttrDef)
		resolve = func(id string, inherited map[string]AttrDef) {
			merged := map[string]AttrDef{}
			for k, v := range inherited {
				merged[k] = v
			}
			for _, a := range byID[id].Attributes {
				merged[a.Key] = a
			}
			keys := make([]string, 0, len(merged))
			for k := range merged {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			defs := make([]AttrDef, 0, len(keys))
			for _, k := range keys {
				defs = append(defs, merged[k])
			}
			newSchema[id] = defs
			for _, ch := range children[id] {
				resolve(ch, merged)
			}
		}
		resolve(rootID, map[string]AttrDef{})

		// Subtree-wide key sets for the root index.
		searchableSet := map[string]bool{}
		allSet := map[string]bool{}
		for _, cid := range subtree {
			for _, a := range newSchema[cid] {
				allSet[a.Key] = true
				if a.Searchable {
					searchableSet[a.Key] = true
				}
			}
		}
		searchKeys := sortedKeys(searchableSet)
		allKeys := sortedKeys(allSet)
		for _, cid := range subtree {
			newRoot[cid] = rootID
		}
		newSearchable[rootID] = searchKeys
		newAllKeys[rootID] = allKeys
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.root = newRoot
	s.schema = newSchema
	s.searchable = newSearchable
	s.allKeys = newAllKeys
	s.roots = roots
}

// Roots returns the sorted root category ids (one index per root).
func (s *Store) Roots() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, len(s.roots))
	copy(out, s.roots)
	return out
}

// RootOf returns the root category id for a category, or "" when unknown.
func (s *Store) RootOf(categoryID string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.root[categoryID]
}

// Schema returns the resolved (inherited) attribute schema for a category, or
// nil when the category is unknown or has no registered schema.
func (s *Store) Schema(categoryID string) []AttrDef {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.schema[categoryID]
}

// SearchableKeys returns the searchable attribute keys for a root index
// (union over the subtree), sorted.
func (s *Store) SearchableKeys(rootID string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, len(s.searchable[rootID]))
	copy(out, s.searchable[rootID])
	return out
}

// AllKeys returns every attribute key in a root's subtree (searchable or
// not), sorted — used to build index filterable attributes so filter strings
// on any known key are accepted.
func (s *Store) AllKeys(rootID string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, len(s.allKeys[rootID]))
	copy(out, s.allKeys[rootID])
	return out
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
