package main

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// The coverage gate must refuse every way the two lists can rot.
func TestCoverageContract(t *testing.T) {
	const (
		op       = `{"get":{"operationId":"list","responses":{"200":{}}}}`
		excluded = `[{"Source":"b.go","Pattern":"GET /b","Reason":"covered by a separate contract","Contract":"contract.md"}]`
	)
	mounts := []route{{pattern: "GET /a", file: "a.go"}, {pattern: "GET /b", file: "b.go"}}
	for _, tc := range []struct {
		name, paths, exclusions, want string
		routes                        []route
	}{
		{"complete", `{"/a":` + op + `}`, excluded, "", mounts},
		{"stale exclusion", `{"/a":` + op + `}`, excluded, "stale route exclusions", mounts[:1]},
		{"documented and excluded", `{"/a":` + op + `,"/b":{"get":{"operationId":"b","responses":{"200":{}}}}}`, excluded, "still excluded", mounts},
		{"unmounted operation", `{"/a":` + op + `,"/c":{"get":{"operationId":"c","responses":{"200":{}}}}}`, excluded, "no source mount", mounts},
		{"duplicate id", `{"/a":` + op + `,"/c":` + op + `}`, excluded, "duplicate operationId", mounts},
		{"no responses", `{"/a":{"get":{"operationId":"list"}}}`, excluded, "missing responses", mounts},
		{"malformed operation", `{"/a":{"get":3}}`, excluded, "invalid operation", mounts},
		{"non-method keys are fine", `{"/a":{"parameters":[],"get":{"operationId":"list","responses":{"200":{}}}}}`, excluded, "", mounts},
		{"unexplained exclusion", `{"/a":` + op + `}`, `[{"Source":"b.go","Pattern":"GET /b","Reason":"later","Contract":"contract.md"}]`, "invalid or duplicate exclusion", mounts},
		{"contract missing", `{"/a":` + op + `}`, `[{"Source":"b.go","Pattern":"GET /b","Reason":"covered by a separate contract","Contract":"gone.md"}]`, "exclusion contract", mounts},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			require.NoError(t, os.Mkdir("docs", 0o755))
			require.NoError(t, os.WriteFile("contract.md", nil, 0o644))
			require.NoError(t, os.WriteFile("docs/api-spec.yaml", []byte(`{"paths":`+tc.paths+`}`), 0o644))
			require.NoError(t, os.WriteFile("docs/api-exclusions.json", []byte(tc.exclusions), 0o644))
			err := checkCoverage(tc.routes)
			if tc.want == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.want)
		})
	}
}
