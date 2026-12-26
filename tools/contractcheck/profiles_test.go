package main

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// Compile all supplemental profiles, including failure shapes and transport
// extensions that a successful live request would never exercise.
func TestOpenAPIProfileSchemas(t *testing.T) {
	t.Chdir("../..")
	c := jsonschema.NewCompiler()
	const specPath = "docs/api-spec.yaml"
	data, err := os.ReadFile(specPath)
	require.NoError(t, err)
	var spec map[string]any
	require.NoError(t, yaml.Unmarshal(data, &spec))
	require.NoError(t, c.AddResource(specPath, spec))
	for _, name := range []string{"resources", "transports", "vectors"} {
		path := "docs/api-" + name + ".json"
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		var profile map[string]any
		require.NoError(t, json.Unmarshal(data, &profile))
		require.NoError(t, c.AddResource(path, profile))
		for def := range profile["$defs"].(map[string]any) {
			_, err = c.Compile(path + "#/$defs/" + def)
			require.NoError(t, err, path+" "+def)
		}
	}
	var walk func(string, any)
	walk = func(pointer string, node any) {
		switch v := node.(type) {
		case map[string]any:
			if ref, ok := v["$ref"].(string); ok && strings.HasPrefix(ref, "./api-") {
				_, err := c.Compile(pointer)
				require.NoError(t, err, pointer)
			}
			if examples, ok := v["examples"].(map[string]any); ok && v["schema"] != nil {
				schema, err := c.Compile(pointer + "/schema")
				require.NoError(t, err, pointer)
				for name, example := range examples {
					obj, ok := example.(map[string]any)
					require.True(t, ok, pointer)
					if value, ok := obj["value"]; ok {
						require.NoError(t, schema.Validate(value), pointer+" "+name)
					}
				}
			}
			for k, child := range v {
				walk(pointer+"/"+strings.NewReplacer("~", "~0", "/", "~1").Replace(k), child)
			}
		case []any:
			for i, child := range v {
				walk(pointer+"/"+strconv.Itoa(i), child)
			}
		}
	}
	walk(specPath+"#/paths", spec["paths"])
}
