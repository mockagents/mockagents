package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/types"
)

func errorOf(t *testing.T, evs []Event) map[string]any {
	t.Helper()
	ev := firstEvent(evs, "error")
	if ev == nil {
		t.Fatalf("no error event in %v", typesOf(evs))
	}
	return ev["error"].(map[string]any)
}

// The beta-flat and the GA-nested spelling of one setting must land in the same
// place, with GA winning when a client sends both.
func TestBetaAndGASettingsConverge(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"beta formats": {
			`{"input_audio_format":"g711_ulaw","output_audio_format":"g711_alaw","modalities":["text"],"tool_choice":"none"}`,
			`"format":{"type":"audio/pcmu"}|"format":{"type":"audio/pcma"}|"output_modalities":["text"]|"tool_choice":"none"`,
		},
		"ga formats": {
			`{"audio":{"input":{"format":{"type":"audio/pcmu"}},"output":{"format":{"type":"audio/pcma"},"speed":1.5}}}`,
			`"format":{"type":"audio/pcmu"}|"format":{"type":"audio/pcma"}|"speed":1.5`,
		},
		"ga wins": {
			`{"input_audio_format":"pcm16","audio":{"input":{"format":{"type":"audio/pcmu"}}}}`,
			`"format":{"type":"audio/pcmu"}`,
		},
		"unknown beta format is ignored": {`{"input_audio_format":"mp3"}`, `"type":"audio/pcm"`},
	} {
		s := NewSession("s", "", fakeGen("ok"))
		evs := s.Handle(context.Background(), &ClientEvent{Type: "session.update", Session: json.RawMessage(tc.in)})
		out, err := json.Marshal(firstEvent(evs, "session.updated"))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range strings.Split(tc.want, "|") {
			if !strings.Contains(string(out), want) {
				t.Errorf("%s: missing %s in %s", name, want, out)
			}
		}
	}
}

func TestStrictUpdate_UnknownAudioSection(t *testing.T) {
	s := NewSession("s", "", fakeGen("ok"))
	s.SetStrict(true)
	update := func(raw string) []Event {
		return s.Handle(context.Background(), &ClientEvent{Type: "session.update", Session: json.RawMessage(raw)})
	}
	if e := errorOf(t, update(`{"audio":{"loopback":{}}}`)); e["param"] != "session.audio.loopback" {
		t.Errorf("param = %v", e["param"])
	}
	if e := errorOf(t, update(`{"audio":{"input":{"gain":2}}}`)); e["param"] != "session.audio.input.gain" {
		t.Errorf("param = %v", e["param"])
	}
	if evs := update(`{"audio":{"input":{"noise_reduction":{"type":"near_field"}}}}`); firstEvent(evs, "session.updated") == nil {
		t.Errorf("valid input settings refused: %v", evs)
	}
}

func TestOversizedInputsAreRefused(t *testing.T) {
	s := NewSession("s", "", fakeGen("ok"))
	evs := s.Handle(context.Background(), &ClientEvent{Type: "session.update", EventID: strings.Repeat("e", maxClientEventIDBytes+1)})
	if e := errorOf(t, evs); e["param"] != "event_id" || e["event_id"] != nil {
		t.Errorf("oversized event_id must be refused and not echoed: param %v", e["param"])
	}

	huge := json.RawMessage(`{"instructions":"` + strings.Repeat("x", MaxSessionConfigBytes) + `"}`)
	if _, _, ok := ValidateSessionPayload(huge); ok {
		t.Error("oversized mint payload accepted")
	}
	s.SeedConfig(json.RawMessage(`{"instructions":"short"}`))
	s.SeedConfig(huge)
	if s.cfg.instructions != "short" {
		t.Errorf("an oversized seed replaced the config (%d bytes)", len(s.cfg.instructions))
	}
}

func TestExpiryIsReportedForBothSessionKinds(t *testing.T) {
	for _, kind := range []string{"realtime", "transcription"} {
		s := NewSession("s", "", fakeGen("ok"))
		s.SeedConfig(json.RawMessage(`{"type":"` + kind + `"}`))
		s.SetExpiry(1234)
		sess := s.Greeting()[0]["session"].(map[string]any)
		if s.ExpiresAt() != 1234 || sess["expires_at"] != int64(1234) || sess["type"] != kind {
			t.Errorf("%s: %v", kind, sess)
		}
	}
}

func TestUnusableTurnDetectionDisablesVAD(t *testing.T) {
	for _, td := range []string{`null`, `5`, `{"type":"telepathy"}`} {
		s := NewSession("s", "", fakeGen("ok"))
		s.cfg.turnDetection = json.RawMessage(td)
		s.refreshVAD()
		if s.vad != nil {
			t.Errorf("turn_detection %s left VAD running", td)
		}
	}
	for eagerness, want := range map[string]int{"low": 8000, "high": 2000, "auto": 4000} {
		s := NewSession("s", "", fakeGen("ok"))
		enableVAD(t, s, `{"turn_detection":{"type":"semantic_vad","eagerness":"`+eagerness+`"}}`)
		if s.vad.cfg.SilenceDurationMs != want {
			t.Errorf("%s: %d ms, want %d", eagerness, s.vad.cfg.SilenceDurationMs, want)
		}
	}
}

func TestResponseInputCoversEveryItemKind(t *testing.T) {
	ctx := context.Background()
	var seen []engine.RequestMessage
	s := NewSession("s", "", func(_ context.Context, _, _ string, h []engine.RequestMessage) (*engine.Response, error) {
		seen = h
		return &engine.Response{Content: "ok"}, nil
	})
	for _, item := range []string{
		`{"id":"call","type":"function_call","name":"f","call_id":"c","arguments":"{}"}`,
		`{"id":"out","type":"function_call_output","call_id":"c","output":"42"}`,
		`{"id":"said","type":"message","role":"assistant","content":[{"type":"output_audio","transcript":"spoken"}]}`,
		`{"id":"mute","type":"message","role":"user","content":[{"type":"input_image"}]}`,
	} {
		if evs := s.Handle(ctx, &ClientEvent{Type: "conversation.item.create", Item: json.RawMessage(item)}); firstEvent(evs, "error") != nil {
			t.Fatalf("%s: %v", item, evs)
		}
	}
	want := []engine.RequestMessage{{Role: "assistant"}, {Role: "tool", Content: "42"}, {Role: "assistant", Content: "spoken"}}
	for name, input := range map[string]string{
		"inline": `[{"type":"function_call","name":"f"},{"type":"function_call_output","output":"42"},
			{"type":"message","role":"assistant","content":[{"type":"output_audio","transcript":"spoken"}]},{"type":"message","content":"opaque"},{"type":"mcp_call"}]`,
		"references": `[{"type":"item_reference","id":"call"},{"type":"item_reference","id":"out"},{"type":"item_reference","id":"said"},{"type":"item_reference","id":"mute"}]`,
	} {
		seen = nil
		s.Handle(ctx, &ClientEvent{Type: "response.create", Response: json.RawMessage(`{"conversation":"none","input":` + input + `}`)})
		if len(seen) != len(want) {
			t.Errorf("%s: engine saw %+v", name, seen)
			continue
		}
		for i := range want {
			if seen[i].Role != want[i].Role || seen[i].Content != want[i].Content {
				t.Errorf("%s[%d] = %+v, want %+v", name, i, seen[i], want[i])
			}
		}
	}
}

func TestResponseOverridesAndEmptyOutputs(t *testing.T) {
	ctx := context.Background()
	s := NewSession("s", "", fakeGen(""))
	evs := s.Handle(ctx, &ClientEvent{Type: "response.create", Response: json.RawMessage(
		`{"modalities":["text"],"audio":{"output":{"format":{"type":"audio/pcma"}}}}`)})
	if done := firstEvent(evs, "response.output_text.done"); done == nil || done["text"] != "(no content)" {
		t.Errorf("beta modalities must select text, and an empty reply must stay visible: %v", typesOf(evs))
	}
	for name, gen := range map[string]Generator{
		"nil response": func(context.Context, string, string, []engine.RequestMessage) (*engine.Response, error) {
			return nil, nil
		},
		"error": func(context.Context, string, string, []engine.RequestMessage) (*engine.Response, error) {
			return nil, errors.New("boom")
		},
	} {
		evs := NewSession("s", "", gen).Handle(ctx, &ClientEvent{Type: "response.create"})
		done := firstEvent(evs, "response.done")
		if done == nil || done["response"].(map[string]any)["status"] != "failed" {
			t.Errorf("%s: %v", name, typesOf(evs))
		}
	}
}

// Whatever tick a client cancels or truncates at, the stream must stay
// well-formed: every close-out carries exactly what was streamed before it.
func TestPaced_InterruptAtEveryTick(t *testing.T) {
	ctx := context.Background()
	const args = `{"city":"a long enough place name to need several chunks"}`
	gen := fakeGenTool("alpha beta gamma", types.ToolCallSpec{Name: "f", RawArguments: args})
	for _, mode := range []string{"text", "audio"} {
		for _, action := range []string{"cancel", "truncate"} {
			for ticks := range 40 {
				s, fc := pacedSession(t, gen, serverVAD)
				s.Handle(ctx, &ClientEvent{Type: "session.update", Session: json.RawMessage(`{"output_modalities":["` + mode + `"]}`)})
				evs := endVADTurn(t, s)
				for range ticks {
					evs = append(evs, s.Tick(ctx, fc.advance(10*time.Millisecond))...)
				}
				if firstEvent(evs, "response.done") != nil {
					break // ran to completion before the interruption
				}
				if action == "cancel" {
					evs = append(evs, s.Handle(ctx, &ClientEvent{Type: "response.cancel"})...)
				} else {
					added := firstEvent(evs, "conversation.item.added")
					for _, ev := range evs {
						if item, _ := ev["item"].(map[string]any); ev["type"] == "conversation.item.added" && item["role"] == "assistant" {
							added = ev
						}
					}
					if item, _ := added["item"].(map[string]any); item != nil {
						s.truncateInflightItem(item["id"].(string))
					}
					evs = append(evs, drain(t, s, fc, 200)...)
				}
				checkLadder(t, evs, mode+"/"+action, ticks)
			}
		}
	}
}

func checkLadder(t *testing.T, evs []Event, name string, ticks int) {
	t.Helper()
	streamed := map[string]string{}
	opened, closed, done := map[string]bool{}, map[string]bool{}, 0
	for _, ev := range evs {
		id, _ := ev["item_id"].(string)
		switch ev["type"] {
		case "response.output_text.delta", "response.output_audio_transcript.delta", "response.function_call_arguments.delta":
			streamed[id] += ev["delta"].(string)
		case "response.output_text.done":
			if ev["text"] != streamed[id] {
				t.Errorf("%s@%d: text.done %q, streamed %q", name, ticks, ev["text"], streamed[id])
			}
		case "response.output_audio_transcript.done":
			if ev["transcript"] != streamed[id] {
				t.Errorf("%s@%d: transcript.done %q, streamed %q", name, ticks, ev["transcript"], streamed[id])
			}
		case "response.function_call_arguments.done":
			if ev["arguments"] != streamed[id] {
				t.Errorf("%s@%d: arguments.done %q, streamed %q", name, ticks, ev["arguments"], streamed[id])
			}
		case "response.output_item.added":
			opened[ev["item"].(map[string]any)["id"].(string)] = true
		case "response.output_item.done":
			closed[ev["item"].(map[string]any)["id"].(string)] = true
		case "response.done":
			done++
		}
	}
	if done != 1 {
		t.Errorf("%s@%d: %d response.done events", name, ticks, done)
	}
	for id := range opened {
		if !closed[id] {
			t.Errorf("%s@%d: item %s opened but never closed", name, ticks, id)
		}
	}
	for id := range closed {
		if !opened[id] {
			t.Errorf("%s@%d: item %s closed but never opened", name, ticks, id)
		}
	}
}

func TestHelpersOnEmptyAndMalformedValues(t *testing.T) {
	if got := chunkText("  "); len(got) != 1 || got[0] != "  " {
		t.Errorf("chunkText = %q", got)
	}
	if got := chunkArgs(""); len(got) != 1 || got[0] != "" {
		t.Errorf("chunkArgs = %q", got)
	}
	if got := marshalArgs(map[string]any{"c": make(chan int)}); got != "{}" {
		t.Errorf("marshalArgs = %s", got)
	}
	for _, raw := range []string{``, `[`, `{}`} {
		if it := parseItem(json.RawMessage(raw)); it.Type != "message" || it.Role != "user" {
			t.Errorf("parseItem(%q) = %+v", raw, it)
		}
	}
	if got := storedItemText(map[string]any{"content": []any{"odd", map[string]any{"text": "a"}, map[string]any{"transcript": "b"}}}); got != "a b" {
		t.Errorf("storedItemText = %q", got)
	}
}
