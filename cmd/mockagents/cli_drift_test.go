package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func driftFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCLIDrift_MarkdownReportNamesWhatDrifted(t *testing.T) {
	dir := driftFiles(t, map[string]string{
		"sdk.json": `{"id":"x","count":1}`, "provider.json": `{"id":"x","count":1}`, "mock.json": `{"id":7,"count":"1"}`,
		"baseline.json": `{"version":"mockagents-drift-baseline/v1","name":"chat","revision":3,"operation":"test.operation","adapter":"internal/adapter/test.go","sdk":"sdk.json","provider":"provider.json","mock":"mock.json"}`,
		"exceptions.json": `{"version":"mockagents-drift-exceptions/v1","exceptions":[
			{"operation":"test.operation","path":"$.id","rule":"sdk-mock-type-mismatch","owner":"platform","expires":"2999-01-01"}]}`,
	})
	report := filepath.Join(dir, "report.md")
	res := runCLI(t, "drift", "--baseline", filepath.Join(dir, "baseline.json"), "--exceptions", filepath.Join(dir, "exceptions.json"), "-o", report)
	if res.Code == 0 {
		t.Fatalf("critical drift exited 0: %+v", res)
	}
	data, err := os.ReadFile(report)
	if err != nil {
		t.Fatalf("no report written: %v (%+v)", err, res)
	}
	for _, want := range []string{
		"# Provider drift: test.operation", "Adapter: `internal/adapter/test.go`", "Baseline: `chat` revision 3",
		"| platform | 2999-01-01 | `$.id` | sdk-mock-type-mismatch |", "| critical | `$.count` | sdk-mock-type-mismatch |",
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("report lacks %q:\n%s", want, data)
		}
	}
	if strings.Contains(string(data), "| critical | `$.id`") {
		t.Error("an excepted finding is still reported as critical")
	}
}

// A drift gate that cannot read its inputs must fail rather than report "no
// drift". Each optional artifact family is all-or-nothing.
func TestCLIDrift_RefusesIncompleteOrUnreadableInputs(t *testing.T) {
	dir := driftFiles(t, map[string]string{"good.json": `{"id":"x"}`, "bad.json": `{`, "list.json": `["a"]`})
	at := func(name string) string { return filepath.Join(dir, name) }
	base := func(sdk, provider, mock string) []string {
		return []string{"drift", "--operation", "op", "--sdk", at(sdk), "--provider", at(provider), "--mock", at(mock)}
	}
	good := base("good.json", "good.json", "good.json")
	valid := map[string]string{
		"headers": `{"x-id":"1"}`, "enums": `{"$.role":["user"]}`, "events": `["done"]`,
		"errors": `{"limit":{"status":429,"code":"c","body":{"m":"x"}}}`,
	}
	check := func(name, want string, args []string) {
		t.Helper()
		res := runCLI(t, args...)
		if res.Err == nil || res.Code == 0 || !strings.Contains(res.Err.Error(), want) {
			t.Errorf("%s: code %d, err %v, want %q", name, res.Code, res.Err, want)
		}
	}

	check("nothing given", "provide --baseline", []string{"drift"})
	for i, label := range []string{"SDK", "provider", "mock"} {
		for _, file := range []string{"absent.json", "bad.json"} {
			in := []string{"good.json", "good.json", "good.json"}
			in[i] = file
			check(label+" "+file, label+" artifact", base(in[0], in[1], in[2]))
		}
	}
	for family, body := range valid {
		if err := os.WriteFile(at("ok-"+family+".json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		sides := []string{"sdk", "provider", "mock"}
		check(family+" alone", "must be provided together", append(append([]string{}, good...), "--sdk-"+family, at("ok-"+family+".json")))
		for i := range sides {
			for _, file := range []string{"absent.json", "bad.json"} {
				args := append([]string{}, good...)
				for j, side := range sides {
					path := at("ok-" + family + ".json")
					if i == j {
						path = at(file)
					}
					args = append(args, "--"+side+"-"+family, path)
				}
				check(fmt.Sprintf("%s %s %s", family, sides[i], file), "artifact", args)
			}
		}
	}
	check("format", "unsupported format", append(append([]string{}, good...), "--format", "xml"))
	check("ignore path", "", append(append([]string{}, good...), "--ignore-path", "not-a-path"))
	check("exceptions missing", "reading drift exceptions", append(append([]string{}, good...), "--exceptions", at("absent.json")))
	check("exceptions malformed", "", append(append([]string{}, good...), "--exceptions", at("bad.json")))
	check("unwritable report", "", append(append([]string{}, good...), "-o", at("no/such/dir/report.md")))
	if res := runCLI(t, good...); res.Code != 0 {
		t.Errorf("the unmodified inputs must pass: %+v", res)
	}
}

func TestCLIDrift_BaselineArtifactsStayInItsDirectory(t *testing.T) {
	const manifest = `{"version":"mockagents-drift-baseline/v1","name":"n","revision":1,"operation":"op","adapter":"a.go","sdk":%q,"provider":%q,"mock":%q}`
	outside := filepath.ToSlash(filepath.Join(t.TempDir(), "x.json"))
	for i := range 3 {
		for _, ref := range []string{"../x.json", outside} {
			refs := []any{"ok.json", "ok.json", "ok.json"}
			refs[i] = ref
			dir := driftFiles(t, map[string]string{"ok.json": `{}`, "b.json": fmt.Sprintf(manifest, refs...)})
			if res := runCLI(t, "drift", "--baseline", filepath.Join(dir, "b.json")); res.Code == 0 {
				t.Errorf("artifact %d at %s accepted", i, ref)
			}
		}
	}
	dir := driftFiles(t, map[string]string{"ok.json": `{}`, "bad.json": `{`})
	for _, args := range [][]string{
		{"--baseline", filepath.Join(dir, "absent.json")},
		{"--baseline", filepath.Join(dir, "bad.json")},
		{"--baseline", filepath.Join(dir, "bad.json"), "--operation", "op"},
	} {
		if res := runCLI(t, append([]string{"drift"}, args...)...); res.Code == 0 {
			t.Errorf("%v accepted", args)
		}
	}
	if _, err := resolveBaselineArtifact(dir, "../x.json"); err == nil {
		t.Error("resolveBaselineArtifact let a path escape")
	}
	if _, err := resolveBaselineArtifact(dir, filepath.Join(dir, "ok.json")); err == nil {
		t.Error("resolveBaselineArtifact accepted an absolute path")
	}
	if got, err := resolveBaselineArtifact(dir, "sub/../ok.json"); err != nil || got != filepath.Join(dir, "ok.json") {
		t.Errorf("resolveBaselineArtifact = %q, %v", got, err)
	}
}
