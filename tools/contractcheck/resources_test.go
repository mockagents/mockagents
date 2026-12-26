package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mockagents/mockagents/internal/adapter"
	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/engine/state"
	"github.com/mockagents/mockagents/internal/types"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// Exercise dependent requests against a shared registry. Resource IDs, cursors,
// uploads and JSONL records cannot be tested as independent static examples.
func TestResourceContracts(t *testing.T) {
	t.Chdir("../..")
	compiler := jsonschema.NewCompiler()
	data, err := os.ReadFile("docs/api-spec.yaml")
	require.NoError(t, err)
	var spec map[string]any
	require.NoError(t, yaml.Unmarshal(data, &spec))
	require.NoError(t, compiler.AddResource("docs/api-spec.yaml", spec))
	registry := engine.NewAgentRegistry()
	registry.Register(&types.AgentDefinition{APIVersion: types.AgentAPIVersion, Kind: types.AgentKind, Metadata: types.Metadata{Name: "contract"}, Spec: types.AgentSpec{Protocol: "openai-chat-completions", Model: "gpt-4o", Behavior: types.BehaviorConfig{Scenarios: []types.Scenario{{Name: "default", Response: types.ScenarioResponse{Content: "hello"}}}}}})
	eng := engine.NewEngine(registry, state.NewMemoryStore(time.Minute), slog.Default())
	mux := http.NewServeMux()
	for _, a := range adapter.DefaultRegistry(eng).Adapters() {
		for _, route := range a.Routes() {
			mux.HandleFunc(route.Pattern, route.Handler)
		}
	}
	validate := func(pointer string, raw []byte) map[string]any {
		t.Helper()
		sch, err := compiler.Compile(pointer)
		require.NoError(t, err, pointer)
		var v map[string]any
		require.NoError(t, json.Unmarshal(raw, &v), pointer)
		require.NoError(t, sch.Validate(v), pointer)
		return v
	}
	typesByID := map[string]string{}
	request := func(method, path, url, body string, want int, headers ...string) map[string]any {
		t.Helper()
		pointer := "docs/api-spec.yaml#/paths/" + strings.ReplaceAll(path, "/", "~1") + "/" + strings.ToLower(method)
		r := httptest.NewRequest(method, url, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		for i := 0; i < len(headers); i += 2 {
			r.Header.Set(headers[i], headers[i+1])
		}
		if body != "" && r.Header.Get("Content-Type") == "application/json" && want == 200 {
			validate(pointer+"/requestBody/content/application~1json/schema", []byte(body))
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		require.Equal(t, want, w.Code, method+" "+url+" "+w.Body.String())
		media, _, _ := strings.Cut(w.Header().Get("Content-Type"), ";")
		prefix := fmt.Sprintf("%s/responses/%d/content/%s/", pointer, want, strings.ReplaceAll(media, "/", "~1"))
		switch media {
		case "application/json":
			return validate(prefix+"schema", w.Body.Bytes())
		case "application/x-jsonl":
			lines := bytes.Split(bytes.TrimSpace(w.Body.Bytes()), []byte("\n"))
			require.Len(t, lines, 2)
			for _, line := range lines {
				record := validate(prefix+"x-record-schema", line)
				typesByID[record["custom_id"].(string)] = record["result"].(map[string]any)["type"].(string)
			}
			return nil
		case "application/octet-stream":
			sch, err := compiler.Compile(prefix + "schema")
			require.NoError(t, err)
			require.NoError(t, sch.Validate(w.Body.String()))
			return map[string]any{"raw": w.Body.Bytes()}
		default:
			t.Fatalf("unexpected media type %s", media)
			return nil
		}
	}
	const conversations = "/v1/conversations"
	const oneConversation = conversations + "/{id}"
	const items = oneConversation + "/items"
	const item = items + "/{item_id}"
	created := request("POST", conversations, conversations, "", 200)
	convURL := conversations + "/" + created["id"].(string)
	request("GET", oneConversation, convURL, "", 200)
	request("POST", oneConversation, convURL, `{"metadata":{"topic":"delivery"}}`, 200)
	added := request("POST", items, convURL+"/items", `{"items":[{"role":"user","content":"hello"},{"type":"function_call","call_id":"test","name":"lookup","arguments":"{}"},{"type":"function_call_output","call_id":"test","output":"done"}]}`, 200)
	firstID := added["first_id"].(string)
	page := request("GET", items, convURL+"/items?order=asc&after="+firstID+"&limit=1", "", 200)
	require.Equal(t, true, page["has_more"])
	itemURL := convURL + "/items/" + firstID
	request("GET", item, itemURL, "", 200)
	request("DELETE", item, itemURL, "", 200)
	request("GET", item, itemURL, "", 404)
	request("DELETE", oneConversation, convURL, "", 200)

	const files = "/v1/files"
	const oneFile = files + "/{id}"
	const download = oneFile + "/content"
	const batch = "/v1/batches"
	const oneBatch = batch + "/{id}"
	line := `{"custom_id":"one","method":"POST","url":"/v1/responses","body":{"model":"gpt-4o","input":"hello"}}`
	validate("docs/api-spec.yaml#/paths/~1v1~1files/post/requestBody/content/multipart~1form-data/x-batch-input-record", []byte(line))
	var dataFile bytes.Buffer
	upload := multipart.NewWriter(&dataFile)
	require.NoError(t, upload.WriteField("purpose", "batch"))
	f, err := upload.CreateFormFile("file", "input.jsonl")
	require.NoError(t, err)
	_, err = fmt.Fprintln(f, line+"\n"+line)
	require.NoError(t, err)
	require.NoError(t, upload.Close())
	file := request("POST", files, files, dataFile.String(), 200, "Content-Type", upload.FormDataContentType())
	fileID := file["id"].(string)
	request("GET", oneFile, files+"/"+fileID, "", 200)
	request("GET", files, files+"?purpose=batch", "", 200)
	batchBody := fmt.Sprintf(`{"endpoint":"/v1/responses","input_file_id":"%s"}`, fileID)
	result := request("POST", batch, batch, batchBody, 200)
	batchURL := batch + "/" + result["id"].(string)
	request("GET", oneBatch, batchURL, "", 200)
	request("GET", batch, batch, "", 200)
	for _, k := range []string{"output_file_id", "error_file_id"} {
		raw := request("GET", download, files+"/"+result[k].(string)+"/content", "", 200)
		validate("docs/api-spec.yaml#/paths/~1v1~1files~1{id}~1content/get/responses/200/content/application~1octet-stream/x-batch-records/"+k, raw["raw"].([]byte))
	}
	request("POST", oneBatch+"/cancel", batchURL+"/cancel", "", 409)
	const delay = "X-Mockagents-Batch-Delay-Ms"
	delayed := request("POST", batch, batch, batchBody, 200, delay, "600000")
	request("POST", oneBatch+"/cancel", batch+"/"+delayed["id"].(string)+"/cancel", "", 200)
	request("DELETE", oneFile, files+"/"+fileID, "", 200)
	request("POST", batch, batch, batchBody, 404)

	const messages = "/v1/messages/batches"
	const oneMessage = messages + "/{id}"
	const count = "/v1/messages/count_tokens"
	params := `{"model":"gpt-4o","messages":[{"role":"user","content":"hello"}],"max_tokens":16}`
	request("POST", count, count, params, 401)
	request("POST", count, count, params, 200, "X-Api-Key", "test")
	msgBody := fmt.Sprintf(`{"requests":[{"custom_id":"good","params":%s},{"custom_id":"bad","params":{}}]}`, params)
	msg := request("POST", messages, messages, msgBody, 200)
	msgURL := messages + "/" + msg["id"].(string)
	request("GET", messages, messages, "", 200)
	request("GET", oneMessage, msgURL, "", 200)
	request("POST", oneMessage+"/cancel", msgURL+"/cancel", "", 200)
	request("GET", oneMessage+"/results", msgURL+"/results", "", 200)
	require.Equal(t, map[string]string{"good": "succeeded", "bad": "errored"}, typesByID)
	request("DELETE", oneMessage, msgURL, "", 200)
	pending := request("POST", messages, messages, msgBody, 200, delay, "600000")
	pendingURL := messages + "/" + pending["id"].(string)
	request("GET", oneMessage+"/results", pendingURL+"/results", "", 400)
	request("DELETE", oneMessage, pendingURL, "", 400)
}
