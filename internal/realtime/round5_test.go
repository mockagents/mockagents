// Round-5 fidelity regression tests (2026-07-02 eval): phantom items on early
// cancel, chain repair on delete, out-of-band item scoping, session.update
// mid-speech, voice locking, and assorted wire-shape corrections.
package realtime

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func mkUserItem(id, text string) *ClientEvent {
	return &ClientEvent{Type: "conversation.item.create",
		Item: []byte(`{"id":"` + id + `","type":"message","role":"user","content":[{"type":"input_text","text":"` + text + `"}]}`)}
}

// T-F3: deleting the chain-tail item must repair lastItemID — the next item
// chains off the new tail, not off an id the server itself would reject.
func TestDeleteTailRepairsChain(t *testing.T) {
	ctx := context.Background()
	s := NewSession("sd", "", fakeGen("ok"))
	s.Handle(ctx, mkUserItem("item_a", "one"))
	s.Handle(ctx, mkUserItem("item_b", "two"))

	if evs := s.Handle(ctx, &ClientEvent{Type: "conversation.item.delete", ItemID: "item_b"}); evs[0]["type"] != "conversation.item.deleted" {
		t.Fatalf("delete = %v", typesOf(evs))
	}
	added := firstEvent(s.Handle(ctx, mkUserItem("item_c", "three")), "conversation.item.added")
	if added["previous_item_id"] != "item_a" {
		t.Errorf("after tail delete, previous_item_id = %v, want item_a", added["previous_item_id"])
	}

	// Deleting everything empties the chain: the next item is first (prev null).
	s.Handle(ctx, &ClientEvent{Type: "conversation.item.delete", ItemID: "item_a"})
	s.Handle(ctx, &ClientEvent{Type: "conversation.item.delete", ItemID: "item_c"})
	added = firstEvent(s.Handle(ctx, mkUserItem("item_d", "four")), "conversation.item.added")
	if added["previous_item_id"] != nil {
		t.Errorf("after deleting all items, previous_item_id = %v, want null", added["previous_item_id"])
	}
}

// T-F2 (S1): a session.update that does not change turn_detection (voice,
// instructions, tools — routine mid-call, e.g. Agents-SDK handoffs) must not
// wipe an in-progress speech cycle: the turn still commits with the
// pre-announced item id and gets its auto-response.
func TestSessionUpdateMidSpeechKeepsTurn(t *testing.T) {
	ctx := context.Background()
	s := NewSession("su", "gpt-realtime", fakeGen("still with you"))
	enableVAD(t, s, serverVAD)

	evs := s.Handle(ctx, &ClientEvent{Type: "input_audio_buffer.append", Audio: pcmChunk(200, speechAmp)})
	started := firstEvent(evs, "input_audio_buffer.speech_started")
	if started == nil {
		t.Fatalf("speech append = %v, want speech_started", typesOf(evs))
	}
	pending := started["item_id"].(string)

	// Mid-speech instructions update — turn_detection untouched.
	upd := s.Handle(ctx, &ClientEvent{Type: "session.update",
		Session: []byte(`{"instructions":"be brief"}`)})
	if upd[0]["type"] != "session.updated" {
		t.Fatalf("session.update = %v", typesOf(upd))
	}

	// Silence ends the turn: it must still commit with the pre-announced id and
	// auto-respond — under the old code the speech cycle was wiped and the
	// silence appends returned nothing (turn dropped).
	evs = s.Handle(ctx, &ClientEvent{Type: "input_audio_buffer.append", Audio: pcmChunk(600, quietAmp)})
	committed := firstEvent(evs, "input_audio_buffer.committed")
	if committed == nil {
		t.Fatalf("turn-end after mid-speech update = %v, want the commit ladder", typesOf(evs))
	}
	if committed["item_id"] != pending {
		t.Errorf("committed item_id = %v, want the pre-announced %q", committed["item_id"], pending)
	}
	if firstEvent(evs, "response.done") == nil {
		t.Errorf("turn-end must auto-respond; got %v", typesOf(evs))
	}

	// Changing turn_detection applies the new config; a SAME-TYPE change
	// carries the live speech cycle over (round-6 R6-9 — dropping the turn on
	// a tuning tweak was the T-F2 bug in another coat). Switching detector
	// types starts a fresh cycle.
	s.Handle(ctx, &ClientEvent{Type: "input_audio_buffer.append", Audio: pcmChunk(200, speechAmp)})
	s.Handle(ctx, &ClientEvent{Type: "session.update",
		Session: []byte(`{"audio":{"input":{"turn_detection":{"type":"server_vad","silence_duration_ms":900}}}}`)})
	if s.vad == nil || s.vad.cfg.SilenceDurationMs != 900 {
		t.Errorf("changed turn_detection not applied: %+v", s.vad)
	}
	if !s.vad.speechActive {
		t.Error("a same-type turn_detection change must preserve the speech cycle")
	}
	s.Handle(ctx, &ClientEvent{Type: "session.update",
		Session: []byte(`{"audio":{"input":{"turn_detection":{"type":"semantic_vad"}}}}`)})
	if s.vad == nil || s.vad.speechActive {
		t.Error("switching detector types must start a fresh speech cycle")
	}
}

// LC-1: after a response has produced assistant audio the voice is locked —
// a differing voice rejects the WHOLE session.update with the verbatim GA
// error; re-sending the current voice stays accepted.
func TestVoiceLockedAfterAudio(t *testing.T) {
	ctx := context.Background()
	s := NewSession("sv5", "", fakeGen("spoken answer"))

	// Before any audio: voice changes freely.
	if evs := s.Handle(ctx, &ClientEvent{Type: "session.update",
		Session: []byte(`{"audio":{"output":{"voice":"marin"}}}`)}); evs[0]["type"] != "session.updated" {
		t.Fatalf("pre-audio voice change = %v", typesOf(evs))
	}

	s.Handle(ctx, &ClientEvent{Type: "response.create"}) // default modalities → audio

	evs := s.Handle(ctx, &ClientEvent{Type: "session.update",
		Session: []byte(`{"audio":{"output":{"voice":"cedar"}}}`)})
	if evs[0]["type"] != "error" {
		t.Fatalf("post-audio voice change = %v, want error", typesOf(evs))
	}
	errObj := evs[0]["error"].(map[string]any)
	if errObj["code"] != "cannot_update_voice" || errObj["type"] != "invalid_request_error" {
		t.Errorf("error = %v, want invalid_request_error/cannot_update_voice", errObj)
	}
	if errObj["message"] != "Cannot update a conversation's voice if assistant audio is present." {
		t.Errorf("message = %q, want the verbatim GA capture", errObj["message"])
	}
	if errObj["param"] != nil {
		t.Errorf("param = %v, want null", errObj["param"])
	}
	if contains(typesOf(evs), "session.updated") {
		t.Error("a rejected update must not emit session.updated")
	}
	if s.effectiveVoice() != "marin" {
		t.Errorf("voice = %q, want the locked marin", s.effectiveVoice())
	}

	// Re-sending the SAME voice (plus other fields) is not a change.
	evs = s.Handle(ctx, &ClientEvent{Type: "session.update",
		Session: []byte(`{"instructions":"shorter","audio":{"output":{"voice":"marin"}}}`)})
	if evs[0]["type"] != "session.updated" {
		t.Errorf("same-voice update = %v, want session.updated", typesOf(evs))
	}

	// A text-only session never locks.
	s2 := NewSession("sv6", "", fakeGen("typed answer"))
	s2.Handle(ctx, &ClientEvent{Type: "session.update", Session: []byte(`{"output_modalities":["text"]}`)})
	s2.Handle(ctx, &ClientEvent{Type: "response.create"})
	if evs := s2.Handle(ctx, &ClientEvent{Type: "session.update",
		Session: []byte(`{"audio":{"output":{"voice":"cedar"}}}`)}); evs[0]["type"] != "session.updated" {
		t.Errorf("text-only session locked the voice: %v", typesOf(evs))
	}
}

// T-F4: a response.create while VAD speech is active occupies the inflight
// slot; when the turn then ends, the commit must not forward-reference an
// unannounced item and the auto-response is QUEUED (not eaten) — it runs when
// the inflight completes.
func TestPaced_ResponseCreateMidSpeechQueuesAutoResponse(t *testing.T) {
	ctx := context.Background()
	s, fc := pacedSession(t, fakeGen("manual then auto"), serverVAD)

	// The user starts speaking; the client fires a manual response mid-speech.
	s.Handle(ctx, &ClientEvent{Type: "input_audio_buffer.append", Audio: pcmChunk(200, speechAmp)})
	if evs := s.Handle(ctx, &ClientEvent{Type: "response.create"}); firstEvent(evs, "response.created") == nil {
		t.Fatalf("mid-speech response.create = %v", typesOf(evs))
	}

	// The turn ends while that response is in flight.
	evs := s.Handle(ctx, &ClientEvent{Type: "input_audio_buffer.append", Audio: pcmChunk(600, quietAmp)})
	committed := firstEvent(evs, "input_audio_buffer.committed")
	if committed == nil {
		t.Fatalf("turn end = %v, want the commit ladder", typesOf(evs))
	}
	if committed["previous_item_id"] != nil {
		t.Errorf("commit forward-references an unannounced item: %v", committed["previous_item_id"])
	}
	if contains(typesOf(evs), "response.created") {
		t.Fatal("a second response must not stack while one is in flight")
	}

	// Draining completes the manual response AND then runs the queued
	// auto-response for the committed turn.
	rest := drain(t, s, fc, 300)
	dones := 0
	for _, ev := range rest {
		if ev["type"] == "response.done" {
			dones++
		}
	}
	if dones != 2 {
		t.Fatalf("drained response.done count = %d, want 2 (inflight + queued auto-response); got %v", dones, typesOf(rest))
	}
}

// T-F5: cancellation close-out honors the delta-concatenation invariant — the
// .done events, the stored item, and usage carry exactly the deltas the client
// received, never the full never-streamed transcript.
func TestPaced_CancelCloseOutCarriesEmittedPrefix(t *testing.T) {
	ctx := context.Background()
	s, fc := pacedSession(t, fakeGen("alpha beta gamma delta"), serverVAD)
	endVADTurn(t, s)

	// One event per tick: output_item.added, conversation.item.added,
	// content_part.added, transcript.delta("alpha "), audio.delta.
	var streamed string
	for range 5 {
		for _, ev := range s.Tick(ctx, fc.advance(10*time.Millisecond)) {
			if ev["type"] == "response.output_audio_transcript.delta" {
				streamed += ev["delta"].(string)
			}
		}
	}
	if streamed != "alpha " {
		t.Fatalf("setup: streamed %q, want %q", streamed, "alpha ")
	}

	evs := s.Handle(ctx, &ClientEvent{Type: "response.cancel"})
	if td := firstEvent(evs, "response.output_audio_transcript.done"); td == nil || td["transcript"] != streamed {
		t.Errorf("transcript.done = %v, want the emitted prefix %q", td, streamed)
	}
	if pd := firstEvent(evs, "response.content_part.done"); pd == nil || pd["part"].(map[string]any)["transcript"] != streamed {
		t.Errorf("content_part.done = %v, want part transcript %q", pd, streamed)
	}
	item := firstEvent(evs, "response.output_item.done")["item"].(map[string]any)
	if got := item["content"].([]any)[0].(map[string]any)["transcript"]; got != streamed {
		t.Errorf("item transcript = %v, want %q", got, streamed)
	}
	usage := firstEvent(evs, "response.done")["response"].(map[string]any)["usage"].(map[string]any)
	if usage["output_tokens"] != 1 {
		t.Errorf("usage output_tokens = %v, want 1 (only %q streamed)", usage["output_tokens"], streamed)
	}
}

// T-F5: a content part whose content_part.added never emitted must not be
// fabricated at close-out; the announced item still closes with empty content,
// and a head-cancel bills zero output tokens.
func TestPaced_CancelBeforePartOpenSkipsPartEvents(t *testing.T) {
	ctx := context.Background()
	s, fc := pacedSession(t, fakeGen("never streamed"), serverVAD)
	endVADTurn(t, s)

	// Announce the item (output_item.added, conversation.item.added) but stop
	// before content_part.added.
	s.Tick(ctx, fc.advance(10*time.Millisecond))
	s.Tick(ctx, fc.advance(10*time.Millisecond))

	evs := s.Handle(ctx, &ClientEvent{Type: "response.cancel"})
	for _, typ := range []string{"response.content_part.added", "response.content_part.done",
		"response.output_audio_transcript.done", "response.output_audio.done"} {
		if firstEvent(evs, typ) != nil {
			t.Errorf("fabricated %s for a part that never opened; got %v", typ, typesOf(evs))
		}
	}
	itemDone := firstEvent(evs, "response.output_item.done")
	if itemDone == nil {
		t.Fatalf("the announced item must still close out; got %v", typesOf(evs))
	}
	item := itemDone["item"].(map[string]any)
	if item["status"] != "incomplete" {
		t.Errorf("item status = %v, want incomplete", item["status"])
	}
	if content := item["content"].([]any); len(content) != 0 {
		t.Errorf("item content = %v, want empty (nothing streamed)", content)
	}
	usage := firstEvent(evs, "response.done")["response"].(map[string]any)["usage"].(map[string]any)
	if usage["output_tokens"] != 0 {
		t.Errorf("usage output_tokens = %v, want 0 (nothing streamed)", usage["output_tokens"])
	}
}

// R4-2: an out-of-band completion is not the end of the user's turn — it must
// not arm the idle timeout; and cancellation clears any idle deadline.
func TestIdleTimer_OOBAndCancelHygiene(t *testing.T) {
	ctx := context.Background()
	idleVAD := `{"audio":{"input":{"turn_detection":{"type":"server_vad","idle_timeout_ms":5000}}}}`

	s := NewSession("soi", "", fakeGen("side"))
	fc := newFakeClock()
	s.SetClock(fc.now)
	enableVAD(t, s, idleVAD)
	s.Handle(ctx, &ClientEvent{Type: "response.create", Response: []byte(`{"conversation":"none"}`)})
	if dl, ok := s.NextDeadline(); ok {
		t.Errorf("OOB completion armed the idle timeout (deadline %v)", dl)
	}

	s2, fc2 := pacedSession(t, fakeGen("cancel me"), idleVAD)
	endVADTurn(t, s2)
	s2.Tick(ctx, fc2.advance(10*time.Millisecond))
	s2.Handle(ctx, &ClientEvent{Type: "response.cancel"})
	if dl, ok := s2.NextDeadline(); ok {
		t.Errorf("deadline %v survived response.cancel (would fire a spurious [silence] idle turn)", dl)
	}
}

// R4-5: max_output_tokens is range-validated (GA: an integer 1..4096 or
// "inf") on both session.update and response.create — negatives and
// out-of-range values were previously echoed back as effective config.
func TestMaxOutputTokensValidated(t *testing.T) {
	ctx := context.Background()
	s := NewSession("smt", "", fakeGen("ok"))

	for _, bad := range []string{`{"max_output_tokens":-5}`, `{"max_output_tokens":0}`,
		`{"max_output_tokens":4097}`, `{"max_output_tokens":2.5}`, `{"max_output_tokens":"lots"}`} {
		evs := s.Handle(ctx, &ClientEvent{Type: "session.update", Session: []byte(bad)})
		if evs[0]["type"] != "error" || evs[0]["error"].(map[string]any)["param"] != "session.max_output_tokens" {
			t.Errorf("session.update %s = %v, want invalid_value on session.max_output_tokens", bad, evs[0])
		}
	}
	for _, good := range []string{`{"max_output_tokens":1}`, `{"max_output_tokens":4096}`, `{"max_output_tokens":"inf"}`} {
		if evs := s.Handle(ctx, &ClientEvent{Type: "session.update", Session: []byte(good)}); evs[0]["type"] != "session.updated" {
			t.Errorf("session.update %s = %v, want session.updated", good, typesOf(evs))
		}
	}

	evs := s.Handle(ctx, &ClientEvent{Type: "response.create", Response: []byte(`{"max_output_tokens":-1}`)})
	if evs[0]["type"] != "error" || evs[0]["error"].(map[string]any)["param"] != "response.max_output_tokens" {
		t.Errorf("response.create override = %v, want invalid_value on response.max_output_tokens", evs[0])
	}
}

// R4-6: minted ids skip client-supplied collisions — a client item occupying
// the next id in the predictable minted sequence must not be overwritten.
func TestNextIDSkipsClientCollisions(t *testing.T) {
	s := NewSession("sm", "", fakeGen("ok"))
	for i := 1; i <= 5; i++ {
		s.items[fmt.Sprintf("item_sm_%d", i)] = map[string]any{}
	}
	id := s.nextID("item")
	if _, taken := s.items[id]; taken {
		t.Fatalf("nextID returned an id that already exists: %q", id)
	}
	if id != "item_sm_6" {
		t.Errorf("id = %q, want item_sm_6 (skip past the occupied sequence)", id)
	}
}

// R4-7: threshold 0 must not classify digital silence as speech (0 >= 0 held
// forever under the old comparison).
func TestVADThresholdZeroSilenceIsNotSpeech(t *testing.T) {
	ctx := context.Background()
	s := NewSession("sz", "", fakeGen("ok"))
	enableVAD(t, s, `{"audio":{"input":{"turn_detection":{"type":"server_vad","threshold":0}}}}`)
	evs := s.Handle(ctx, &ClientEvent{Type: "input_audio_buffer.append", Audio: pcmChunk(400, quietAmp)})
	if firstEvent(evs, "input_audio_buffer.speech_started") != nil {
		t.Error("digital silence classified as speech at threshold 0")
	}
	// Real audio still triggers at threshold 0.
	if evs := s.Handle(ctx, &ClientEvent{Type: "input_audio_buffer.append", Audio: pcmChunk(400, speechAmp)}); firstEvent(evs, "input_audio_buffer.speech_started") == nil {
		t.Error("speech not detected at threshold 0")
	}
}

// TR-1: whisper-1 does not stream — it emits ONE transcription delta carrying
// the full transcript; the gpt-4o-transcribe models stream word deltas.
func TestTranscriptionDeltaGranularity(t *testing.T) {
	ctx := context.Background()
	countDeltas := func(model string) (n int, last string) {
		s := NewSession("st", "", fakeGen("ok"))
		s.Handle(ctx, &ClientEvent{Type: "session.update",
			Session: []byte(`{"audio":{"input":{"transcription":{"model":"` + model + `"}}}}`)})
		s.Handle(ctx, &ClientEvent{Type: "input_audio_buffer.append", Audio: pcmChunk(100, speechAmp)})
		for _, ev := range s.Handle(ctx, &ClientEvent{Type: "input_audio_buffer.commit"}) {
			if ev["type"] == "conversation.item.input_audio_transcription.delta" {
				n++
				last, _ = ev["delta"].(string)
			}
		}
		return n, last
	}
	if n, last := countDeltas("whisper-1"); n != 1 || last != audioInputPlaceholder {
		t.Errorf("whisper-1 deltas = %d (last %q), want exactly 1 carrying the full transcript", n, last)
	}
	if n, _ := countDeltas("gpt-4o-transcribe"); n < 2 {
		t.Errorf("gpt-4o-transcribe deltas = %d, want streamed word chunks", n)
	}
}

// ERR-1: truncating a non-assistant-audio item errors with the real capture's
// shape — code null, param null, this exact message.
func TestTruncateNonAssistantErrorShape(t *testing.T) {
	ctx := context.Background()
	s := NewSession("str", "", fakeGen("ok"))
	s.Handle(ctx, mkUserItem("item_u1", "hello"))
	evs := s.Handle(ctx, &ClientEvent{Type: "conversation.item.truncate", ItemID: "item_u1"})
	if evs[0]["type"] != "error" {
		t.Fatalf("truncate user item = %v, want error", typesOf(evs))
	}
	errObj := evs[0]["error"].(map[string]any)
	if errObj["code"] != nil {
		t.Errorf("code = %v, want null (real capture)", errObj["code"])
	}
	if errObj["message"] != "Only model output audio messages can be truncated" {
		t.Errorf("message = %q, want the verbatim capture", errObj["message"])
	}
	if errObj["param"] != nil {
		t.Errorf("param = %v, want null", errObj["param"])
	}
}

// MCP mis-ack: an unrecognized item type (the GA MCP item family) is acked
// with its TRUE type — not warped into {type:"message", role:"user"}.
func TestUnrecognizedItemTypeEchoed(t *testing.T) {
	ctx := context.Background()
	s := NewSession("smc", "", fakeGen("ok"))
	evs := s.Handle(ctx, &ClientEvent{Type: "conversation.item.create",
		Item: []byte(`{"type":"mcp_list_tools","id":"mcpl_1"}`)})
	added := firstEvent(evs, "conversation.item.added")
	if added == nil {
		t.Fatalf("MCP item create = %v", typesOf(evs))
	}
	item := added["item"].(map[string]any)
	if item["type"] != "mcp_list_tools" {
		t.Errorf("acked type = %v, want mcp_list_tools", item["type"])
	}
	if _, hasRole := item["role"]; hasRole {
		t.Errorf("acked MCP item must not carry a role: %v", item)
	}
}

// T-F6: an out-of-band response's items belong to no conversation — they are
// listed in ITS response.done output but must not be retrievable or anchor the
// conversation chain.
func TestOutOfBandItemsNotRetrievable(t *testing.T) {
	ctx := context.Background()
	s := NewSession("so", "", fakeGen("side answer"))
	s.Handle(ctx, mkUserItem("item_u", "main topic"))

	evs := s.Handle(ctx, &ClientEvent{Type: "response.create", Response: []byte(`{"conversation":"none"}`)})
	output := firstEvent(evs, "response.done")["response"].(map[string]any)["output"].([]any)
	if len(output) == 0 {
		t.Fatal("OOB response must still list its output items")
	}
	oobID := output[0].(map[string]any)["id"].(string)

	got := s.Handle(ctx, &ClientEvent{Type: "conversation.item.retrieve", ItemID: oobID})
	if got[0]["type"] != "error" || got[0]["error"].(map[string]any)["code"] != "item_not_found" {
		t.Errorf("OOB item retrieve = %v, want item_not_found (it joined no conversation)", got[0])
	}
	// The chain tail is untouched by the OOB response.
	added := firstEvent(s.Handle(ctx, mkUserItem("item_v", "next")), "conversation.item.added")
	if added["previous_item_id"] != "item_u" {
		t.Errorf("after OOB response, previous_item_id = %v, want item_u", added["previous_item_id"])
	}
}

// One socket cannot grow session memory without bound (audit M-32, review
// P-07): past the caps the oldest items and history entries are dropped.
func TestSessionMemoryIsBounded(t *testing.T) {
	s := NewSession("bounded", "", fakeGen("ok"))
	ctx := context.Background()
	for i := 0; i < maxSessionItems+500; i++ {
		s.Handle(ctx, &ClientEvent{Type: "conversation.item.create", Item: []byte(
			`{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}`)})
	}
	if len(s.items) > maxSessionItems || len(s.itemOrder) > maxSessionItems {
		t.Fatalf("items=%d itemOrder=%d, want <= %d", len(s.items), len(s.itemOrder), maxSessionItems)
	}
	if len(s.history) > maxSessionHistory {
		t.Fatalf("history=%d, want <= %d", len(s.history), maxSessionHistory)
	}
	if s.lastItemID == "" {
		t.Fatal("the conversation tail must survive trimming")
	}
	if s.RetainedBytes() > MaxSessionRetainedBytes {
		t.Fatalf("retained bytes=%d, want <= %d", s.RetainedBytes(), MaxSessionRetainedBytes)
	}

	// Large but valid items are admitted while oldest copies are evicted by
	// bytes, not merely by the 4,096-entry count limit.
	large := strings.Repeat("x", 256<<10)
	for i := 0; i < 40; i++ {
		s.Handle(ctx, mkUserItem(fmt.Sprintf("item_large_%d", i), large))
	}
	if s.RetainedBytes() > MaxSessionRetainedBytes {
		t.Fatalf("large-item retained bytes=%d, want <= %d", s.RetainedBytes(), MaxSessionRetainedBytes)
	}
	if _, ok := s.items["item_large_39"]; !ok {
		t.Fatal("latest legitimate item was evicted instead of older state")
	}

	// One item whose stored item plus history copy cannot fit is rejected
	// before either representation mutates the session.
	beforeItems, beforeBytes := len(s.items), s.RetainedBytes()
	evs := s.Handle(ctx, mkUserItem("item_too_large", strings.Repeat("z", MaxSessionRetainedBytes)))
	if firstEvent(evs, "error") == nil {
		t.Fatal("oversized item was accepted")
	}
	if len(s.items) != beforeItems || s.RetainedBytes() != beforeBytes {
		t.Fatalf("oversized rejection mutated state: items=%d bytes=%d", len(s.items), s.RetainedBytes())
	}
	tool := []byte(`{"id":"item_tool_too_large","type":"function_call_output","call_id":"call_1","output":"` +
		strings.Repeat("z", MaxSessionRetainedBytes) + `"}`)
	if ev := firstEvent(s.Handle(ctx, &ClientEvent{Type: "conversation.item.create", Item: tool}), "error"); ev == nil {
		t.Fatal("oversized duplicated tool output was accepted")
	}
	if len(s.items) != beforeItems || s.RetainedBytes() != beforeBytes {
		t.Fatal("oversized tool-output rejection mutated retained state")
	}
}

func TestRetainedAdmissionTransactions(t *testing.T) {
	ctx := context.Background()

	// Synthetic accounting makes the session full without allocating a large
	// payload. The current tail is protected because the new item explicitly
	// inserts after it; the small history entry alone cannot reclaim enough.
	rejected := NewSession("transaction-reject", "", fakeGen("ok"))
	rejected.Handle(ctx, mkUserItem("keep", "small"))
	rejected.itemBytes["keep"] = MaxSessionRetainedBytes - rejected.historyBytes[0]
	rejected.retainedBytes = MaxSessionRetainedBytes
	deadline := time.Unix(1_700_000_000, 0)
	rejected.idleAt, rejected.idleFired = deadline, true
	beforeItemText := storedItemText(rejected.items["keep"])
	beforeHistory := rejected.history[0]
	beforeHistoryBytes := rejected.historyBytes[0]
	create := mkUserItem("new", "small")
	create.PreviousItemID = "keep"
	if ev := firstEvent(rejected.Handle(ctx, create), "error"); ev == nil {
		t.Fatal("admission with insufficient reclaimable space was accepted")
	}
	if len(rejected.items) != 1 || storedItemText(rejected.items["keep"]) != beforeItemText {
		t.Fatal("rejected admission changed retained items")
	}
	if len(rejected.itemOrder) != 1 || rejected.itemOrder[0] != "keep" || rejected.lastItemID != "keep" {
		t.Fatalf("rejected admission changed item order: %v tail=%q", rejected.itemOrder, rejected.lastItemID)
	}
	if len(rejected.history) != 1 || !reflect.DeepEqual(rejected.history[0], beforeHistory) ||
		len(rejected.historyBytes) != 1 || rejected.historyBytes[0] != beforeHistoryBytes {
		t.Fatal("rejected admission changed history or its accounting")
	}
	if rejected.retainedBytes != MaxSessionRetainedBytes || rejected.itemBytes["keep"] != MaxSessionRetainedBytes-beforeHistoryBytes {
		t.Fatal("rejected admission changed retained-byte accounting")
	}
	if rejected.idleAt != deadline || !rejected.idleFired {
		t.Fatal("rejected admission changed the idle timer")
	}

	// A successful plan evicts the oldest unprotected item and clears the
	// vacated backing-array slot so its string reference is released.
	evicted := NewSession("transaction-evict", "", fakeGen("ok"))
	evicted.items["old"] = map[string]any{"id": "old"}
	evicted.items["keep"] = map[string]any{"id": "keep"}
	evicted.itemBytes["old"] = 256
	evicted.itemBytes["keep"] = MaxSessionRetainedBytes - 256
	evicted.retainedBytes = MaxSessionRetainedBytes
	evicted.itemOrder = make([]string, 2, 4)
	evicted.itemOrder[0], evicted.itemOrder[1] = "old", "keep"
	evicted.lastItemID = "keep"
	backing := evicted.itemOrder[:cap(evicted.itemOrder)]
	if !evicted.makeRetainedRoom(128, "keep") {
		t.Fatal("admission with reclaimable space was rejected")
	}
	if _, ok := evicted.items["old"]; ok {
		t.Fatal("oldest unprotected item survived successful eviction")
	}
	if _, ok := evicted.items["keep"]; !ok {
		t.Fatal("protected item was evicted")
	}
	if len(evicted.itemOrder) != 1 || evicted.itemOrder[0] != "keep" || evicted.retainedBytes != MaxSessionRetainedBytes-256 {
		t.Fatalf("successful eviction left order=%v bytes=%d", evicted.itemOrder, evicted.retainedBytes)
	}
	if backing[1] != "" {
		t.Fatalf("removed itemOrder backing slot retained %q", backing[1])
	}
}

func TestSessionConfigurationMemoryIsBounded(t *testing.T) {
	s := NewSession("config-bounded", "", fakeGen("ok"))
	ctx := context.Background()
	first := []byte(`{"instructions":"` + strings.Repeat("a", 300<<10) + `"}`)
	if ev := firstEvent(s.Handle(ctx, &ClientEvent{Type: "session.update", Session: first}), "session.updated"); ev == nil {
		t.Fatal("ordinary session configuration was rejected")
	}
	second := []byte(`{"tools":[{"type":"function","name":"x","description":"` + strings.Repeat("b", 300<<10) + `"}]}`)
	if ev := firstEvent(s.Handle(ctx, &ClientEvent{Type: "session.update", Session: second}), "error"); ev == nil {
		t.Fatal("cumulative oversized session configuration was accepted")
	}
	if s.cfg.instructions != strings.Repeat("a", 300<<10) || len(s.cfg.tools) != 0 {
		t.Fatal("rejected session configuration changed the effective config")
	}
}

func TestCommittedAudioMemoryIsBounded(t *testing.T) {
	s := NewSession("audio-bounded", "", fakeGen("ok"))
	ctx := context.Background()
	for i := 0; i < 12; i++ {
		s.Handle(ctx, &ClientEvent{Type: "input_audio_buffer.append", Audio: pcmChunk(10_000, quietAmp)})
		if ev := firstEvent(s.Handle(ctx, &ClientEvent{Type: "input_audio_buffer.commit"}), "error"); ev != nil {
			t.Fatalf("ordinary audio commit %d was rejected: %v", i, ev)
		}
	}
	if s.RetainedBytes() > MaxSessionRetainedBytes {
		t.Fatalf("committed-audio retained bytes=%d, want <= %d", s.RetainedBytes(), MaxSessionRetainedBytes)
	}
	if len(s.items) >= 12 {
		t.Fatal("repeated committed audio was bounded only by item count")
	}
	if _, ok := s.items[s.lastItemID]; !ok {
		t.Fatal("latest committed audio is not retrievable after byte eviction")
	}
}
