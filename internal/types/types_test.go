package types

import (
	"encoding/json"
	"testing"
)

func TestMCPContentBlockWireShape(t *testing.T) {
	for name, tc := range map[string]struct {
		in   MCPContentBlock
		want string
	}{
		"text":           {MCPContentBlock{Type: "text", Text: "hi"}, `{"type":"text","text":"hi"}`},
		"image":          {MCPContentBlock{Type: "image", Data: "AA==", MimeType: "image/png"}, `{"type":"image","data":"AA==","mimeType":"image/png"}`},
		"text resource":  {MCPContentBlock{Type: "resource", URI: "file:///a", MimeType: "text/plain", Text: "hi"}, `{"resource":{"mimeType":"text/plain","text":"hi","uri":"file:///a"},"type":"resource"}`},
		"blob resource":  {MCPContentBlock{Type: "resource", URI: "file:///a", Blob: "AA=="}, `{"resource":{"blob":"AA==","uri":"file:///a"},"type":"resource"}`},
		"empty resource": {MCPContentBlock{Type: "resource"}, `{"resource":{},"type":"resource"}`},
	} {
		got, err := json.Marshal(tc.in)
		if err != nil || string(got) != tc.want {
			t.Errorf("%s: %s (%v), want %s", name, got, err, tc.want)
		}
	}
}

func TestToolCallSpecArguments(t *testing.T) {
	for name, tc := range map[string]struct {
		in   ToolCallSpec
		want string
	}{
		"none":        {ToolCallSpec{}, "{}"},
		"object":      {ToolCallSpec{Arguments: map[string]any{"a": 1}}, `{"a":1}`},
		"raw wins":    {ToolCallSpec{RawArguments: `{"a":`, Arguments: map[string]any{"a": 1}}, `{"a":`},
		"unencodable": {ToolCallSpec{Arguments: map[string]any{"a": make(chan int)}}, "{}"},
	} {
		if got := tc.in.ArgumentsJSON(); got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
	if (ToolCallSpec{}).ArgumentsObject() == nil {
		t.Error("providers require an object, never null")
	}
}

func TestJSONSchemaObjectToJSON(t *testing.T) {
	if b, err := (JSONSchemaObject{}).ToJSON(); err != nil || b != nil {
		t.Errorf("empty schema = %s, %v; want no schema at all", b, err)
	}
	if b, err := (JSONSchemaObject{"type": "object"}).ToJSON(); err != nil || string(b) != `{"type":"object"}` {
		t.Errorf("schema = %s, %v", b, err)
	}
}
