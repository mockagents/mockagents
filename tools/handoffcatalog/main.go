// Command handoffcatalog generates the public HTTP route and Go model references.
// Run it from the repository root after staging new source files.
// With -check it writes nothing and fails if a committed catalog is stale.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const catalogDir = "docs/reference"

type route struct{ pattern, handler, file, surface string }

func main() {
	check := flag.Bool("check", false, "verify API route coverage and that the committed catalogs are current, without writing them")
	flag.Parse()
	if err := run(catalogDir, *check); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(outDir string, check bool) error {
	filesRaw, err := exec.Command("git", "ls-files", "-z").Output()
	if err != nil {
		return err
	}
	files := trackedFiles(string(filesRaw))
	var models strings.Builder
	models.WriteString("# Go model field dictionary\n\nGenerated from named Go structs with JSON or YAML tags in production source (including SDK Go types). Tables preserve exact tags and Go field types. `omitempty` describes serialization, **not** validation or requiredness. Pointer fields distinguish omission from explicit zero. `-` excludes a field. Untagged embedded fields are shown where present. See the [API contracts](../api-contracts.md) for wire formats and validation rules.\n\n")
	fset := token.NewFileSet()
	var routes []route
	var unresolvedRoutes []string
	floors := map[string]string{}
	modelCount := 0
	for _, file := range files {
		if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(filepath.Dir(file))
		constants := map[string]string{}
		ast.Inspect(f, func(n ast.Node) bool {
			if vs, ok := n.(*ast.ValueSpec); ok {
				for i, name := range vs.Names {
					if i < len(vs.Values) {
						if s, ok := eval(vs.Values[i], constants); ok {
							constants[name.Name] = s
						}
					}
				}
			}
			return true
		})
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, sp := range gen.Specs {
				ts, ok := sp.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				tagged := false
				for _, field := range st.Fields.List {
					if field.Tag != nil {
						tag, _ := strconv.Unquote(field.Tag.Value)
						if strings.Contains(tag, "json:") || strings.Contains(tag, "yaml:") {
							tagged = true
						}
					}
				}
				if !tagged {
					continue
				}
				modelCount++
				// No line number in the link: it would make an edit anywhere above
				// the type change this catalog.
				fmt.Fprintf(&models, "## %s.%s\n\nSource: [%s](../../%s).\n\n", pkg, ts.Name.Name, file, file)
				models.WriteString("| Go field | Go type | JSON tag | YAML tag | Source field note |\n| --- | --- | --- | --- | --- |\n")
				for _, field := range st.Fields.List {
					tag := ""
					if field.Tag != nil {
						tag, _ = strconv.Unquote(field.Tag.Value)
					}
					jt, yt := reflect.StructTag(tag).Get("json"), reflect.StructTag(tag).Get("yaml")
					if jt == "" && yt == "" && len(field.Names) > 0 {
						continue
					}
					names := []string{}
					for _, n := range field.Names {
						names = append(names, n.Name)
					}
					if len(names) == 0 {
						names = append(names, "(embedded)")
					}
					note := strings.TrimSpace(field.Doc.Text() + " " + field.Comment.Text())
					fmt.Fprintf(&models, "| `%s` | `%s` | `%s` | `%s` | %s |\n", strings.Join(names, ", "), clean(expr(fset, field.Type)), clean(jt), clean(yt), clean(note))
				}
				models.WriteString("\n")
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if kv, ok := n.(*ast.KeyValueExpr); ok && file == "internal/server/route_authz.go" {
				if key, ok := eval(kv.Key, constants); ok {
					floors[key] = expr(fset, kv.Value)
				}
			}
			if cl, ok := n.(*ast.CompositeLit); ok && strings.HasPrefix(file, "internal/adapter/") {
				pattern, handler := "", ""
				for _, el := range cl.Elts {
					kv, ok := el.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					id, ok := kv.Key.(*ast.Ident)
					if !ok {
						continue
					}
					if id.Name == "Pattern" {
						var resolved bool
						pattern, resolved = eval(kv.Value, constants)
						if !resolved {
							unresolvedRoutes = append(unresolvedRoutes, fmt.Sprintf("%s:%d", file, fset.Position(kv.Pos()).Line))
						}
					}
					if id.Name == "Handler" {
						handler = expr(fset, kv.Value)
					}
				}
				if pattern != "" {
					routes = append(routes, route{pattern, handler, file, "provider"})
				}
			}
			if call, ok := n.(*ast.CallExpr); ok {
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				idx := -1
				surface := "management"
				switch sel.Sel.Name {
				case "mountManaged":
					idx = 1
				case "Handle", "HandleFunc":
					idx = 0
					surface = "auxiliary"
				}
				if idx >= 0 && idx+1 < len(call.Args) {
					if pattern, ok := eval(call.Args[idx], constants); ok && strings.Contains(pattern, "/") {
						if file == "internal/server/server.go" || file == "cmd/mockagents/mcp.go" || file == "cmd/mockagents/a2a.go" {
							routes = append(routes, route{pattern, expr(fset, call.Args[idx+1]), file, surface})
						}
					}
				}
			}
			return true
		})
	}
	if len(unresolvedRoutes) > 0 {
		return fmt.Errorf("unresolved adapter route expressions: %s", strings.Join(unresolvedRoutes, ", "))
	}
	// Stable, so that mounts sharing a surface and pattern keep source order.
	sort.SliceStable(routes, func(i, j int) bool {
		if routes[i].surface != routes[j].surface {
			return routes[i].surface < routes[j].surface
		}
		return routes[i].pattern < routes[j].pattern
	})
	var api strings.Builder
	api.WriteString("# Mounted HTTP route catalog\n\nGenerated from adapter route literals and main/MCP/A2A mounting calls, including Chroma's composed path. The list includes optional routes. See the [OpenAPI description](../api-spec.yaml) for request and response formats and the [management API guide](../../site/docs/guides/management-api.md) for usage. Management floors apply only in multi-tenant mode; `roleOpen` means any authenticated role except explicitly public probes. Provider routes allow anonymous access and optionally resolve valid MockAgents credentials. Standalone MCP/A2A listeners do not inherit the main server's middleware. `GET` ServeMux patterns also accept `HEAD`.\n\n| Pattern | Surface / role floor | Handler | Source |\n| --- | --- | --- | --- |\n")
	seen := map[string]bool{}
	for _, r := range routes {
		key := r.file + " " + r.pattern
		if seen[key] {
			continue
		}
		seen[key] = true
		floor := r.surface
		if f := floors[r.pattern]; f != "" {
			floor = f
		}
		handler := r.handler
		if strings.Contains(handler, "func(") {
			handler = "inline handler"
		}
		fmt.Fprintf(&api, "| `%s` | `%s` | `%s` | [%s](../../%s) |\n", clean(r.pattern), floor, clean(handler), r.file, r.file)
	}
	if err := checkCoverage(routes); err != nil {
		return err
	}
	outputs := map[string]string{
		"model-fields.md": models.String(),
		"routes.md":       api.String(),
	}
	for name, body := range outputs {
		outputs[name] = strings.TrimRight(body, "\n") + "\n"
	}
	if check {
		return checkCatalogs(outDir, outputs)
	}
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return err
	}
	for name, body := range outputs {
		if err := os.WriteFile(filepath.Join(outDir, name), []byte(body), 0644); err != nil {
			return err
		}
	}
	fmt.Printf("handoffcatalog: %d tagged models, %d route mounts\n", modelCount, len(seen))
	return nil
}

// checkCatalogs reports every catalog in outDir that is missing or differs from
// the generated output. Line endings are ignored: Windows checkouts may use CRLF.
func checkCatalogs(outDir string, outputs map[string]string) error {
	var stale []string
	for name, want := range outputs {
		path := filepath.Join(outDir, name)
		got, err := os.ReadFile(path)
		if err != nil || strings.ReplaceAll(string(got), "\r\n", "\n") != want {
			stale = append(stale, path)
		}
	}
	if len(stale) > 0 {
		slices.Sort(stale)
		return fmt.Errorf("stale generated catalogs: %s; `git add` any new files, run `go run ./tools/handoffcatalog` and commit the result", strings.Join(stale, ", "))
	}
	fmt.Printf("API catalogs: %d files match the source\n", len(outputs))
	return nil
}

// trackedFiles parses `git ls-files -z` output into a sorted list. During a merge
// git lists a conflicted path once per stage, so repeats are dropped: rerunning
// this command is how a conflict in a catalog gets resolved.
func trackedFiles(raw string) []string {
	files := strings.Split(strings.TrimSuffix(raw, "\x00"), "\x00")
	slices.Sort(files)
	return slices.Compact(files)
}

func expr(fset *token.FileSet, n ast.Node) string {
	var b bytes.Buffer
	_ = printer.Fprint(&b, fset, n)
	return b.String()
}
func clean(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, "|", "&#124;")
	s = strings.ReplaceAll(s, "{{", "&#123;&#123;")
	s = strings.ReplaceAll(s, "{%", "&#123;%")
	return s
}
func eval(e ast.Expr, vars map[string]string) (string, bool) {
	switch v := e.(type) {
	case *ast.BasicLit:
		if v.Kind == token.STRING {
			s, err := strconv.Unquote(v.Value)
			return s, err == nil
		}
	case *ast.Ident:
		s, ok := vars[v.Name]
		return s, ok
	case *ast.BinaryExpr:
		if v.Op == token.ADD {
			a, ok := eval(v.X, vars)
			b, ok2 := eval(v.Y, vars)
			return a + b, ok && ok2
		}
	}
	return "", false
}
