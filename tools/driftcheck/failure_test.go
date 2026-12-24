package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoLikeTree builds the minimum tree checkLicenses accepts.
func repoLikeTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	put(t, root, "LICENSE", "Apache License\nVersion 2.0\n")
	put(t, root, "NOTICE", "notice\n")
	put(t, root, "sdk/python/pyproject.toml", "license = \"Apache-2.0\"\n")
	put(t, root, "sdk/typescript/package.json", `{"license":"Apache-2.0"}`)
	put(t, root, "docs/api-spec.yaml", "info: {license: {name: Apache-2.0}}\n")
	for _, dir := range publishedPackageDirs {
		put(t, root, dir+"/LICENSE", "Apache License\r\nVersion 2.0\r\n")
		put(t, root, dir+"/NOTICE", "notice\n")
	}
	return root
}

func put(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Each licence source is broken on its own; the checker must name that one and
// nothing else.
func TestCheckLicenses_CatchesEachSource(t *testing.T) {
	if got := checkLicenses(repoLikeTree(t)); len(got) != 0 {
		t.Fatalf("a consistent tree must pass (line endings aside): %v", got)
	}
	for _, tc := range []struct{ file, body, want string }{
		{"LICENSE", "MIT License\n", "not the Apache 2.0"},
		{"sdk/python/pyproject.toml", "license = \"MIT\"\n", "pyproject.toml"},
		{"sdk/typescript/package.json", `{"license":"MIT"}`, `"MIT"`},
		{"sdk/typescript/package.json", `{`, "parse"},
		{"docs/api-spec.yaml", "info: {license: {name: MIT}}\n", `"MIT"`},
		{"docs/api-spec.yaml", "info: [", "parse"},
		{"sdk/npx/NOTICE", "edited\n", "sdk/npx/NOTICE: differs"},
	} {
		root := repoLikeTree(t)
		put(t, root, tc.file, tc.body)
		if got := checkLicenses(root); !strings.Contains(strings.Join(got, "\n"), tc.want) {
			t.Errorf("%s = %q: %v, want %q", tc.file, tc.body, got, tc.want)
		}
	}
	for _, file := range []string{"LICENSE", "NOTICE", "sdk/python/pyproject.toml", "sdk/typescript/package.json", "docs/api-spec.yaml", "sdk/vitest/LICENSE"} {
		root := repoLikeTree(t)
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(file))); err != nil {
			t.Fatal(err)
		}
		if got := checkLicenses(root); !strings.Contains(filepath.ToSlash(strings.Join(got, "\n")), file) {
			t.Errorf("missing %s: %v", file, got)
		}
	}
}

func TestSpecChecks_UnreadableOrBrokenDocument(t *testing.T) {
	root := t.TempDir()
	put(t, root, "broken.yaml", "a: [")
	put(t, root, "dangling.yaml", "a: {$ref: '#/components/schemas/Gone'}\nb: 3\n")
	for name, check := range map[string]func(string) []string{"refs": checkAPIRefs, "schemas": checkSpecSchemas} {
		for _, file := range []string{"absent.yaml", "broken.yaml", "dangling.yaml"} {
			if got := check(filepath.Join(root, file)); len(got) != 1 {
				t.Errorf("%s on %s: %v, want one problem", name, file, got)
			}
		}
	}
	if resolveRef(map[string]any{"b": 3}, "#/b/c") {
		t.Error("a $ref through a scalar cannot resolve")
	}
}

func TestSchemaProperties_FollowsCompositionAndRejectsTheUnresolvable(t *testing.T) {
	obj := func(names ...string) map[string]any {
		props := map[string]any{}
		for _, n := range names {
			props[n] = map[string]any{}
		}
		return map[string]any{"properties": props}
	}
	ref := func(name string) map[string]any { return map[string]any{"$ref": "#/components/schemas/" + name} }
	all := map[string]any{
		"Base":  obj("id"),
		"Full":  map[string]any{"allOf": []any{ref("Base"), obj("extra")}},
		"Cycle": map[string]any{"allOf": []any{ref("Cycle")}},
	}
	got, err := schemaProperties(ref("Full"), all)
	if err != nil || len(got) != 2 || !got["id"] || !got["extra"] {
		t.Errorf("composed schema = %v, %v", got, err)
	}
	for want, node := range map[string]any{
		"cyclic":             ref("Cycle"),
		"does not resolve":   map[string]any{"allOf": []any{ref("Gone")}},
		"non-local":          map[string]any{"$ref": "other.yaml#/X"},
		"not an object":      "text",
		"declares no proper": map[string]any{},
	} {
		if _, err := schemaProperties(node, all); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %q", node, err, want)
		}
	}
	for _, spec := range []map[string]any{{}, {"components": map[string]any{}}} {
		if got := checkSchemaFields(spec); len(got) != 1 {
			t.Errorf("%v: %v", spec, got)
		}
	}
}
