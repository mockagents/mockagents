// Command incident routes a service alert and drafts a bulletin over SSE.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type event struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Data   any    `json:"data"`
}
type report struct {
	Decision string  `json:"decision"`
	Summary  string  `json:"summary"`
	Events   []event `json:"events"`
}

type route struct {
	Nodes []struct {
		ID       string `json:"node_id"`
		Response struct {
			Content string `json:"content"`
		} `json:"response"`
	} `json:"nodes"`
}

type usage struct {
	Prompt     int `json:"prompt_tokens"`
	Completion int `json:"completion_tokens"`
}

type stream struct {
	Text   string `json:"text"`
	Chunks int    `json:"chunks"`
	Finish string `json:"finish_reason"`
	Done   bool   `json:"done"`
	Usage  *usage `json:"usage,omitempty"`
}

// A clean EOF can still mean an interrupted response. Require both completion signals.
func readStream(body io.Reader) (stream, error) {
	var result stream
	var text strings.Builder
	scanner := bufio.NewScanner(io.LimitReader(body, 1<<20))
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			result.Done = true
			break
		}
		var frame struct {
			Usage   *usage `json:"usage"`
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				Finish string `json:"finish_reason"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &frame); err != nil {
			return stream{}, err
		}
		if len(frame.Choices) == 0 && frame.Usage != nil && result.Finish != "" && result.Usage == nil {
			result.Usage = frame.Usage
			continue
		}
		if len(frame.Choices) != 1 || result.Finish != "" {
			return stream{}, errors.New("unexpected stream frame")
		}
		choice := frame.Choices[0]
		if choice.Delta.Content != "" {
			text.WriteString(choice.Delta.Content)
			result.Chunks++
		}
		result.Finish = choice.Finish
	}
	result.Text = text.String()
	return result, scanner.Err()
}

func run(base, scenario string) (report, error) {
	var r report
	alert := "Checkout outage"
	if scenario == "latency" {
		alert = "Slow responses"
	}
	client := &http.Client{
		Timeout:       4 * time.Second,
		Transport:     &http.Transport{Proxy: nil},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	post := func(path string, payload any) (*http.Response, error) {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}
		return client.Post(base+path, "application/json", bytes.NewReader(data))
	}
	resp, err := post("/api/v1/pipelines/incident-routing/run", map[string]string{"input": alert})
	if err != nil {
		return r, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return r, fmt.Errorf("routing returned %s", resp.Status)
	}
	var plan route
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&plan); err != nil {
		return r, err
	}
	if len(plan.Nodes) != 2 || plan.Nodes[0].ID != "triage" || plan.Nodes[1].Response.Content == "" {
		return r, errors.New("expected triage and one specialist")
	}
	branch := plan.Nodes[1].ID
	model := "workshop-bulletin"
	switch branch {
	case "monitor":
		model = "workshop-digest"
	case "lead":
		if scenario == "retry" {
			model = "workshop-degraded"
		}
		if scenario == "cut" {
			model = "workshop-interrupted"
		}
	default:
		return r, fmt.Errorf("unrecognized specialist %s", branch)
	}
	r.Events = append(r.Events, event{"Route the alert", "triage → " + branch, map[string]any{"input": alert, "pipeline": plan}})
	payload := map[string]any{"model": model, "stream": true, "stream_options": map[string]bool{"include_usage": true}, "messages": []map[string]string{
		{"role": "user", "content": plan.Nodes[1].Response.Content},
	}}
	for attempt := 1; attempt <= 3; attempt++ {
		resp, err := post("/v1/chat/completions", payload)
		if err != nil {
			return r, err
		}
		r.Events = append(r.Events, event{fmt.Sprintf("Draft bulletin · attempt %d", attempt), resp.Status + " · " + model, map[string]any{"status": resp.StatusCode, "request": payload}})
		if resp.StatusCode == http.StatusServiceUnavailable && attempt < 3 {
			resp.Body.Close()
			time.Sleep(50 * time.Millisecond << (attempt - 1))
			continue
		}
		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
			resp.Body.Close()
			return r, fmt.Errorf("writer returned %s, expected SSE", resp.Status)
		}
		output, err := readStream(resp.Body)
		resp.Body.Close()
		if err != nil {
			return r, err
		}
		r.Events = append(r.Events, event{"Check stream completion", fmt.Sprintf("%d text chunks · [DONE] received: %t", output.Chunks, output.Done), output})
		if output.Text == "" {
			return r, errors.New("empty bulletin")
		}
		if !output.Done || output.Finish != "stop" {
			r.Decision, r.Summary = "withheld", "Incomplete bulletin. Retain the previous status and request a fresh draft."
		} else {
			r.Decision, r.Summary = branch, output.Text
		}
		return r, nil
	}
	return r, errors.New("attempt limit exceeded")
}

func main() {
	port := flag.Int("port", 8080, "local MockAgents port")
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: incident outage|latency|retry|cut [--port 8080]")
		os.Exit(2)
	}
	flag.CommandLine.Parse(os.Args[2:])
	switch os.Args[1] {
	case "outage", "latency", "retry", "cut":
	default:
		fmt.Fprintln(os.Stderr, "unknown incident")
		os.Exit(2)
	}
	if *port < 1 || *port > 65535 || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "invalid arguments")
		os.Exit(2)
	}
	result, err := run(fmt.Sprintf("http://127.0.0.1:%d", *port), os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(result); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
