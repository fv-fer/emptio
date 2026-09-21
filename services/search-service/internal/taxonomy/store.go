// Package taxonomy holds the category tree and per-category attribute
// schemas in memory, populated from taxonomy.changed events. It answers the
// questions the consumer and the search API need: which index a category
// routes to (its root), and how to type an attribute value.
package taxonomy

import (
	"sort"
	"sync"

	"github.com/fv-fer/emptio/internal/pkg/cardattrs"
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
	Unit       string
}

// Category is one node of the tree as carried by the taxonomy event.
type Category struct {
	ID         string
	Name       string
	ParentID   *string
	Attributes []AttrDef
	CardAttrs  []string
}

// Location is one row of the unified locations hierarchy (country → county →
// city → neighbourhood) as carried by the taxonomy event. The store keeps the
// row's name and type (doc enrichment) plus its parent link; coordinates are
// deliberately NOT carried here — a listing's pin comes from the listing
// event, which already resolves the location row's centroid at publish time.
type Location struct {
	ID       string
	Type     string
	Name     string
	ParentID *string
}

// Store is a concurrency-safe snapshot of the taxonomy. It is rebuilt
// wholesale on every taxonomy.changed event (snapshot semantics).
type Store struct {
	mu sync.RWMutex

	// categoryID → root category id
	root map[string]string
	// categoryID → resolved (inherited) attribute schema, deepest wins
	schema map[string][]AttrDef
	// categoryID → attribute keys shown on listing cards (curated, else
	// derived from the resolved schema: first two searchable non-booleans)
	cardAttrs map[string][]string
	// root id → searchable attribute keys in that subtree (deduped, sorted)
	searchable map[string][]string
	// root id → all attribute keys in the subtree (incl. non-searchable)
	allKeys map[string][]string
	// root ids, sorted (stable index ordering)
	roots []string
	// locationID → location row (name/type lookup for doc enrichment)
	locations map[string]Location
}

func NewStore() *Store {
	return &Store{
		root:       map[string]string{},
		schema:     map[string][]AttrDef{},
		cardAttrs:  map[string][]string{},
		searchable: map[string][]string{},
		allKeys:    map[string][]string{},
		locations:  map[string]Location{},
	}
}

// Apply replaces the whole taxonomy snapshot (categories + locations).
func (s *Store) Apply(cats []Category, locs []Location) {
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
	newCardAttrs := map[string][]string{}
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

			if curated := byID[id].CardAttrs; len(curated) > 0 {
				newCardAttrs[id] = curated
			} else if derived := deriveCardAttrs(defs); len(derived) > 0 {
				newCardAttrs[id] = derived
			}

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
	s.cardAttrs = newCardAttrs
	s.searchable = newSearchable
	s.allKeys = newAllKeys
	s.roots = roots
	newLocations := make(map[string]Location, len(locs))
	for _, l := range locs {
		newLocations[l.ID] = l
	}
	s.locations = newLocations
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

// Location returns the location row for an id (name/type lookup used to
// enrich listing docs), or false when the snapshot has no such location.
func (s *Store) Location(id string) (Location, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	l, ok := s.locations[id]
	return l, ok
}

// Schema returns the resolved (inherited) attribute schema for a category, or
// nil when the category is unknown or has no registered schema.
func (s *Store) Schema(categoryID string) []AttrDef {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.schema[categoryID]
}

// CardAttrs returns the attribute keys shown on listing cards for a category
// (curated, else derived from the resolved schema). Empty when the category
// has no usable attributes.
func (s *Store) CardAttrs(categoryID string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, len(s.cardAttrs[categoryID]))
	copy(out, s.cardAttrs[categoryID])
	return out
}

// deriveCardAttrs picks up to three keys from a resolved schema: searchable
// non-booleans first (the interesting facts), booleans only as padding. It is
// the SHARED rule (internal/pkg/cardattrs.Keys), which listings-service calls
// with its own definitions — one implementation, so the fallback a category
// without a curated list gets cannot differ between the index and the payload.
func deriveCardAttrs(defs []AttrDef) []string {
	out := make([]cardattrs.Def, 0, len(defs))
	for _, a := range defs {
		out = append(out, cardattrs.Def{
			Key: a.Key, Label: a.Label, Unit: a.Unit,
			Type: cardattrs.Type(a.Type), Searchable: a.Searchable,
		})
	}
	return cardattrs.Keys(out, nil)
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
