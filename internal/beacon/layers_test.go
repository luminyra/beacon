package beacon

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const modulePrefix = "github.com/luminyra/beacon/"

// TestLayers enforces Luminyra's 4-layer hexagonal dependency rules:
//   - ports never depend on adapters
//   - application never depends on adapters or ports
//   - domain never depends on application, ports, adapters, HTTP, or SQL
func TestLayers(t *testing.T) {
	internal, external := scanImports(t, "../..")
	rules := []struct{ from, to string }{
		{"internal/port/", "internal/adapter/"},
		{"internal/application/", "internal/adapter/"},
		{"internal/application/", "internal/port/"},
		{"internal/domain/", "internal/adapter/"},
		{"internal/domain/", "internal/port/"},
		{"internal/domain/", "internal/application/"},
	}
	checked := 0
	for _, pkg := range sortedKeys(internal) {
		for _, r := range rules {
			if !strings.HasPrefix(pkg+"/", r.from) {
				continue
			}
			checked++
			if path, ok := reaches(internal, pkg, r.to); ok {
				t.Errorf("%s depends on %s: %s", pkg, r.to, strings.Join(path, " -> "))
			}
		}
		if strings.HasPrefix(pkg+"/", "internal/domain/") {
			for _, dep := range external[pkg] {
				for _, forbidden := range []string{"net/http", "database/sql", "github.com/jackc/pgx", "github.com/luminyra/ward"} {
					if dep == forbidden || strings.HasPrefix(dep, forbidden+"/") {
						t.Errorf("domain package %s must not import infrastructure package %s", pkg, dep)
					}
				}
			}
		}
	}
	if checked == 0 {
		t.Fatal("no package checked; the module layout was not found")
	}
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func scanImports(t *testing.T, root string) (internal map[string][]string, external map[string][]string) {
	t.Helper()
	internal = map[string][]string{}
	external = map[string][]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(rel)
		if _, ok := internal[pkg]; !ok {
			internal[pkg] = nil
		}
		for _, spec := range f.Imports {
			p, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if dep, ok := strings.CutPrefix(p, modulePrefix); ok {
				if !slices.Contains(internal[pkg], dep) {
					internal[pkg] = append(internal[pkg], dep)
				}
			} else if !slices.Contains(external[pkg], p) {
				external[pkg] = append(external[pkg], p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return internal, external
}

func reaches(imports map[string][]string, pkg, prefix string) ([]string, bool) {
	seen := map[string]bool{pkg: true}
	var walk func(p string, path []string) ([]string, bool)
	walk = func(p string, path []string) ([]string, bool) {
		for _, dep := range imports[p] {
			next := append(slices.Clip(path), dep)
			if strings.HasPrefix(dep+"/", prefix) {
				return next, true
			}
			if seen[dep] {
				continue
			}
			seen[dep] = true
			if found, ok := walk(dep, next); ok {
				return found, true
			}
		}
		return nil, false
	}
	return walk(pkg, []string{pkg})
}
