package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStreamSignals(t *testing.T) {
	const text = "data: {\"choices\":[{\"delta\":{\"content\":\"Partial\"}}]}\n\n"
	const stop = "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n"
	const done = "data: [DONE]\n\n"
	for _, tc := range []struct {
		name, input, decision string
		invalid               bool
	}{
		{"complete", text + stop + done, "lead", false},
		{"usage", text + stop + "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":9,\"completion_tokens\":10}}\n\n" + done, "lead", false},
		{"eof", text, "withheld", false},
		{"missing-done", text + stop, "withheld", false},
		{"missing-stop", text + done, "withheld", false},
		{"length", text + strings.Replace(stop, "stop", "length", 1) + done, "withheld", false},
		{"malformed", text + "data: {\n", "", true},
		{"empty", stop + done, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/pipelines/incident-routing/run" {
					fmt.Fprint(w, `{"nodes":[{"node_id":"triage"},{"node_id":"lead","response":{"content":"Investigate"}}]}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, tc.input)
			}))
			defer srv.Close()
			result, err := run(srv.URL, "outage")
			if (err != nil) != tc.invalid || result.Decision != tc.decision {
				t.Fatalf("decision=%s err=%v", result.Decision, err)
			}
			if result.Decision != "lead" && strings.Contains(result.Summary, "Partial") {
				t.Fatal("published an incomplete bulletin")
			}
		})
	}
}

func TestRetryLimit(t *testing.T) {
	for _, status := range []int{400, 503} {
		attempts := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/pipelines/incident-routing/run" {
				fmt.Fprint(w, `{"nodes":[{"node_id":"triage"},{"node_id":"lead","response":{"content":"Investigate"}}]}`)
				return
			}
			attempts++
			w.WriteHeader(status)
		}))
		result, err := run(srv.URL, "retry")
		srv.Close()
		want := 1
		if status == 503 {
			want = 3
		}
		if err == nil || result.Summary != "" || attempts != want {
			t.Errorf("status=%d attempts=%d result=%v err=%v", status, attempts, result, err)
		}
	}
}
