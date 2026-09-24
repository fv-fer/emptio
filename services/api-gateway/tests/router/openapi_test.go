// Package router_test holds the one check that keeps the API documentation
// honest: every route the gateway registers is described in docs/api, and every
// path described in docs/api is registered.
//
// It is the highest-value documentation check in this repository, because 74
// routes are too many to keep in step by hand and an undocumented route is how a
// client ends up reverse-engineering. The gateway is the right place for it: it
// is the only place that decides what is public, and its patterns are the
// upstream paths (full-path forwarding, no rewrite).
//
// The spec is read with a deliberately small parser (see specRoutes) rather than
// a YAML dependency. What is being checked is that a path and its methods exist,
// which is a two-level question about indentation; pulling a YAML library into
// the gateway module to answer it would cost more than the thirty lines it
// saves. The specs are still valid OpenAPI — they are just not parsed as such
// here.
package router_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// patternRe matches the method-qualified mux patterns this repository uses
// (`mux.Handle("GET /api/v1/listings/{id}", …)`). The unqualified catch-alls
// (`/api/v1/auth/`, `/api/v1/ws`) are handled separately: they carry no method
// because the service behind them decides.
var patternRe = regexp.MustCompile(`^([A-Z]+) (/api/v1/.*)$`)

// gatewayRoutes reads the router source and returns every registered route.
func gatewayRoutes(t *testing.T) map[string]bool {
	t.Helper()
	src := filepath.Join(repoRoot(t), "services", "api-gateway", "internal", "router", "router.go")
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, src, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", src, err)
	}

	routes := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Handle" {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		unquoted, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		if m := patternRe.FindStringSubmatch(unquoted); m != nil {
			routes[m[1]+" "+m[2]] = true
			return true
		}
		// A method-less pattern is a catch-all PREFIX — `/api/v1/auth/` lets the
		// service behind it register its own paths and gate them itself. Record
		// it under every method: whether any of them exist is the spec's job.
		if strings.HasPrefix(unquoted, "/api/v1") {
			for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
				routes[m+" "+unquoted] = true
			}
		}
		return true
	})
	if len(routes) == 0 {
		t.Fatalf("no routes found in %s — has the router changed shape?", src)
	}
	return routes
}

// covered reports whether a gateway route accounts for a documented operation.
// A pattern ending in `/` is a prefix: it covers every operation beneath it,
// which is exactly how `/api/v1/auth/` and `/api/v1/media/` work.
func covered(pattern, method, path string) bool {
	patMethod, patPath, ok := strings.Cut(pattern, " ")
	if !ok || patMethod != method {
		return false
	}
	if strings.HasSuffix(patPath, "/") {
		return strings.HasPrefix(path, patPath)
	}
	return patPath == path
}

// specRoutes reads every docs/api/*.yaml and returns the operations they
// describe. Two levels of indentation are all that is needed: a path under
// `paths:` sits at two spaces, and its methods at four.
func specRoutes(t *testing.T) map[string]bool {
	t.Helper()
	dir := filepath.Join(repoRoot(t), "docs", "api")
	entries, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("no OpenAPI specs in %s (looked for *.yaml): %v", dir, err)
	}

	pathRe := regexp.MustCompile(`^  (/api/v1[^:]*):\s*$`)
	methodRe := regexp.MustCompile(`^    (get|post|put|patch|delete):\s*$`)

	ops := map[string]bool{}
	for _, entry := range entries {
		body, err := os.ReadFile(entry)
		if err != nil {
			t.Fatalf("read %s: %v", entry, err)
		}
		current := ""
		for _, line := range strings.Split(string(body), "\n") {
			if m := pathRe.FindStringSubmatch(line); m != nil {
				current = m[1]
				continue
			}
			if m := methodRe.FindStringSubmatch(line); m != nil && current != "" {
				ops[strings.ToUpper(m[1])+" "+current] = true
			}
		}
	}
	if len(ops) == 0 {
		t.Fatalf("the specs in %s describe no operations", dir)
	}
	return ops
}

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestEveryGatewayRouteIsDocumented(t *testing.T) {
	routes, spec := gatewayRoutes(t), specRoutes(t)

	var missing []string
	for route := range routes {
		method, path, _ := strings.Cut(route, " ")
		// A prefix pattern (`/api/v1/auth/`, `/api/v1/media/`) is method-agnostic
		// at the gateway — the service behind it decides which verbs exist — so it
		// is documented when the spec describes ANY operation beneath it. An
		// exact pattern must be documented for its own method.
		documented := false
		for op := range spec {
			opMethod, opPath, _ := strings.Cut(op, " ")
			if strings.HasSuffix(path, "/") {
				if strings.HasPrefix(opPath, path) {
					documented = true
					break
				}
				continue
			}
			if opMethod == method && opPath == path {
				documented = true
				break
			}
		}
		if !documented {
			missing = append(missing, route)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("%d registered route(s) are not in docs/api:\n  %s",
			len(missing), strings.Join(missing, "\n  "))
	}
}

func TestEveryDocumentedPathIsRegistered(t *testing.T) {
	routes, spec := gatewayRoutes(t), specRoutes(t)

	var ghosts []string
	for op := range spec {
		method, path, _ := strings.Cut(op, " ")
		registered := false
		for route := range routes {
			if covered(route, method, path) {
				registered = true
				break
			}
		}
		if !registered {
			ghosts = append(ghosts, op)
		}
	}
	sort.Strings(ghosts)
	if len(ghosts) > 0 {
		t.Errorf("%d documented operation(s) are not registered in the gateway:\n  %s",
			len(ghosts), strings.Join(ghosts, "\n  "))
	}
}
