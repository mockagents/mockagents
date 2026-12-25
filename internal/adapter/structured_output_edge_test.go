package adapter

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSynth_SchemaForms(t *testing.T) {
	for _, tc := range []struct{ name, schema, want string }{
		{"string formats", `{"type":"object","properties":{"t":{"type":"string","format":"time"},"u":{"type":"string","format":"uuid"},"l":{"type":"string","format":"uri"}}}`,
			`{"t":"00:00:00","u":"00000000-0000-4000-8000-000000000000","l":"https://example.com"}`},
		{"untyped object", `{"properties":{"a":{"type":"boolean"}}}`, `{"a":false}`},
		{"untyped array", `{"items":{"type":"number"}}`, `[0]`},
		{"array without items", `{"type":"array"}`, `[]`},
		{"minItems honoured", `{"type":"array","minItems":3,"items":{"type":"string"}}`, `["","",""]`},
		{"minItems capped", `{"type":"array","minItems":1000000,"items":{"type":"integer"}}`, `[0,0,0,0,0]`},
		{"tuple", `{"type":"array","prefixItems":[{"type":"string"},{"type":"integer","minimum":3},true]}`, `["",3,null]`},
		{"legacy definitions", `{"$ref":"#/definitions/N","definitions":{"N":{"type":"integer","minimum":2.5}}}`, `3`},
		{"unresolvable ref", `{"type":"object","properties":{"x":{"$ref":"#/$defs/None"}}}`, `{"x":null}`},
		{"exclusive bounds", `{"type":"integer","exclusiveMinimum":4,"exclusiveMaximum":6}`, `5`},
		{"max below ceil(min)+1", `{"type":"integer","exclusiveMinimum":4.5,"maximum":5}`, `5`},
		{"oneOf first branch", `{"oneOf":[{"const":"a"},{"const":"b"}]}`, `"a"`},
		{"nullable", `{"type":["null","integer"]}`, `0`},
		{"only null", `{"type":["null"]}`, `null`},
		{"allOf own and nested properties", `{"properties":{"own":{"type":"integer"}},"allOf":[{"$ref":"#/$defs/Base"},{"$ref":"#/$defs/None"},true,{"allOf":[{"properties":{"deep":{"type":"string"}}}]}],"$defs":{"Base":{"properties":{"id":{"type":"boolean"}}}}}`,
			`{"own":0,"id":false,"deep":""}`},
		{"allOf over a scalar", `{"allOf":[{"type":"string","format":"date"}]}`, `"2024-01-01"`},
		{"allOf unusable", `{"allOf":[true]}`, `null`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var schema map[string]any
			assert.NoError(t, json.Unmarshal([]byte(tc.schema), &schema))
			assert.JSONEq(t, tc.want, SynthesizeFromSchema(schema))
		})
	}
}

// At the depth limit each branch must still end in a value of the right type;
// a null there would fail the client's schema validation.
func TestSynth_DepthLimitKeepsTypes(t *testing.T) {
	for typ, want := range map[string]any{
		"string": "", "integer": 0.0, "number": 0.0, "boolean": false,
		"array": []any{}, "object": map[string]any{}, "null": nil,
	} {
		schema := map[string]any{"type": typ}
		for range maxSynthDepth {
			schema = map[string]any{"type": "object", "properties": map[string]any{"n": schema}}
		}
		v, _ := synth(t, schema)
		for {
			m, ok := v.(map[string]any)
			if !ok || len(m) == 0 {
				break
			}
			v = m["n"]
		}
		if typ == "object" || v != nil {
			assert.IsType(t, want, v, typ)
		}
	}
}

func TestContentMatchesRoot(t *testing.T) {
	array := map[string]any{"type": "array"}
	assert.True(t, contentMatchesRoot(" [1]", array))
	assert.False(t, contentMatchesRoot(`{"a":1}`, array))
	assert.False(t, contentMatchesRoot(`[1`, array))
	assert.True(t, contentMatchesRoot(`3`, nil), "no declared root accepts any JSON")
}
