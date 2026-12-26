package adapter

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/streaming"
	"github.com/mockagents/mockagents/internal/types"
)

// --- Gemini Request Types ---

// GeminiRequest represents a Google Gemini generateContent request body.
// The model and method live in the URL path
// (`/v1/models/{model}:generateContent`, or the same under `/v1beta`), not the
// body.
type GeminiRequest struct {
	Contents          []GeminiContent         `json:"contents"`
	SystemInstruction *GeminiContent          `json:"systemInstruction,omitempty"`
	Tools             []GeminiToolDeclaration `json:"tools,omitempty"`
	GenerationConfig  map[string]any          `json:"generationConfig,omitempty"`
	// ToolConfig carries functionCallingConfig. NONE is always honored
	// (function calls suppressed — R9-5); ANY forcing and
	// allowedFunctionNames are enforced under the strict-tools knob
	// (round-11).
	ToolConfig *GeminiToolConfig `json:"toolConfig,omitempty"`
}

// GeminiToolConfig is the request-side function-calling gate.
type GeminiToolConfig struct {
	FunctionCallingConfig *GeminiFunctionCallingConfig `json:"functionCallingConfig,omitempty"`
}

// GeminiFunctionCallingConfig is the mode + allowlist pair: AUTO (default),
// ANY (must call; optionally limited to allowedFunctionNames), NONE.
type GeminiFunctionCallingConfig struct {
	Mode                 string   `json:"mode,omitempty"`
	AllowedFunctionNames []string `json:"allowedFunctionNames,omitempty"`
}

// GeminiContent is one turn ("user" / "model") or the system instruction,
// carrying one or more parts.
type GeminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []GeminiPart `json:"parts"`
}

// GeminiPart is a single content part. Text, functionCall, functionResponse
// and the two media kinds (inlineData, fileData) are modeled; anything else is
// accepted and ignored.
type GeminiPart struct {
	Text             string                  `json:"text,omitempty"`
	FunctionCall     *GeminiFunctionCall     `json:"functionCall,omitempty"`
	FunctionResponse *GeminiFunctionResponse `json:"functionResponse,omitempty"`
	InlineData       *GeminiInlineData       `json:"inlineData,omitempty"`
	FileData         *GeminiFileData         `json:"fileData,omitempty"`
}

// GeminiInlineData is a media part sent inline as base64. Only the mime type
// is read: the bytes are never decoded, since nothing downstream looks at
// them — the count is what drives has_image matching.
type GeminiInlineData struct {
	MimeType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"`
}

// GeminiFileData is a media part referenced by URI rather than sent inline.
type GeminiFileData struct {
	MimeType string `json:"mimeType,omitempty"`
	FileURI  string `json:"fileUri,omitempty"`
}

// geminiImageParts counts the image parts in one content turn, mirroring what
// the OpenAI adapter counts for image_url and the Anthropic adapter for image
// blocks. Media is matched on its mime type rather than on the part kind:
// inlineData and fileData also carry audio, video and PDFs, and has_image
// means an image.
func geminiImageParts(parts []GeminiPart) int {
	images := 0
	for _, p := range parts {
		if p.InlineData != nil && strings.HasPrefix(strings.ToLower(strings.TrimSpace(p.InlineData.MimeType)), "image/") {
			images++
		}
		if p.FileData != nil && strings.HasPrefix(strings.ToLower(strings.TrimSpace(p.FileData.MimeType)), "image/") {
			images++
		}
	}
	return images
}

// GeminiFunctionResponse is a tool result the client sends back on a follow-up
// turn (role "user"/"function"). Its content is surfaced into the flattened
// message so scenario matching sees tool-result follow-ups.
type GeminiFunctionResponse struct {
	Name     string         `json:"name,omitempty"`
	Response map[string]any `json:"response,omitempty"`
}

// GeminiToolDeclaration wraps the functionDeclarations array of a tool.
type GeminiToolDeclaration struct {
	FunctionDeclarations []GeminiFunctionDecl `json:"functionDeclarations,omitempty"`
}

// GeminiFunctionDecl describes a callable function tool.
type GeminiFunctionDecl struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

// GeminiFunctionCall is an emitted function/tool call. Args uses omitzero so
// an emitted no-arg call renders "args": {} (real-wire shape — R9-6/R9-12)
// while request-side echoes without args stay key-free.
type GeminiFunctionCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args,omitzero"`
}

// --- Gemini Response Types ---

// GeminiResponse represents a Gemini generateContent response.
type GeminiResponse struct {
	Candidates    []GeminiCandidate   `json:"candidates"`
	UsageMetadata GeminiUsageMetadata `json:"usageMetadata"`
	ModelVersion  string              `json:"modelVersion,omitempty"`
}

// GeminiCandidate is a single generation candidate.
type GeminiCandidate struct {
	Content      GeminiContent `json:"content"`
	FinishReason string        `json:"finishReason"`
	Index        int           `json:"index"`
}

// GeminiUsageMetadata reports token counts in Gemini's field names.
type GeminiUsageMetadata struct {
	PromptTokenCount     int `json:"promptTokenCount"`
	CandidatesTokenCount int `json:"candidatesTokenCount"`
	TotalTokenCount      int `json:"totalTokenCount"`
}

// --- Gemini Handler ---

// GeminiHandler handles Google Gemini generateContent API requests.
type GeminiHandler struct {
	Engine *engine.Engine
}

// Name identifies this adapter in logs and diagnostics.
func (h *GeminiHandler) Name() string { return "gemini" }

// Routes returns the Gemini-compatible routes this adapter serves, mounted by
// the server through the adapter Registry (REF-05). Gemini encodes the model
// and method in the final path segment ("{model}:generateContent" or
// "{model}:streamGenerateContent"), so one wildcard route captures both.
//
// Both API versions reach the same handler: Google's Gen AI SDKs default to
// /v1 from 3.0 and to /v1beta before it. The /v1 route is POST-only and one
// segment below OpenAI's GET /v1/models, so the two do not overlap.
func (h *GeminiHandler) Routes() []Route {
	return []Route{
		{Pattern: "POST /v1/models/{modelmethod}", Handler: h.HandleGenerate},
		{Pattern: "POST /v1beta/models/{modelmethod}", Handler: h.HandleGenerate},
	}
}

// ProtocolGoogleGemini is the wire-protocol label recorded on interaction logs
// for this endpoint; it matches the agent-spec `protocol` enum value.
const ProtocolGoogleGemini = "google-gemini"

// HandleGenerate handles POST /v1/models/{model}:generateContent,
// :streamGenerateContent and :countTokens, and the same under /v1beta.
func (h *GeminiHandler) HandleGenerate(w http.ResponseWriter, r *http.Request) {
	// Stamp the protocol first so even a malformed request that never reaches
	// the engine still logs which surface it hit.
	meta := engine.RequestMetaFromContext(r.Context())
	if meta != nil {
		meta.Protocol = ProtocolGoogleGemini
	}

	// The final path segment is "{model}:{method}", e.g.
	// "gemini-1.5-pro:generateContent". Model names contain no colon, so a
	// single Cut on the first colon is unambiguous.
	model, method, ok := strings.Cut(r.PathValue("modelmethod"), ":")
	if !ok || model == "" {
		writeGeminiError(w, http.StatusBadRequest, "INVALID_ARGUMENT",
			"path must end in /models/{model}:generateContent")
		return
	}
	// Dispatch on the method. Every method used to be served as
	// generateContent, so :countTokens and :embedContent returned a
	// GenerateContentResponse, consumed a scenario turn, and — because the
	// quota classifier bills only the two generate methods — ran quota- and
	// spend-exempt (2026-10-06 review E-04).
	switch method {
	case "generateContent", "streamGenerateContent":
	case "countTokens":
		h.handleCountTokens(w, r)
		return
	default:
		writeGeminiError(w, http.StatusNotFound, "NOT_FOUND",
			fmt.Sprintf("method %q is not supported for models/%s (supported: generateContent, streamGenerateContent, countTokens)", method, model))
		return
	}
	stream := method == "streamGenerateContent"

	var req GeminiRequest
	if err := decodeJSONBody(r, &req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeGeminiError(w, http.StatusRequestEntityTooLarge, "INVALID_ARGUMENT", "request body too large")
			return
		}
		writeGeminiError(w, http.StatusBadRequest, "INVALID_ARGUMENT", fmt.Sprintf("invalid JSON: %s", err))
		return
	}
	defer r.Body.Close()

	if len(req.Contents) == 0 {
		writeGeminiError(w, http.StatusBadRequest, "INVALID_ARGUMENT", "contents is required and must not be empty")
		return
	}

	convertedMsgs, imageCount := convertGeminiContents(req.Contents, req.SystemInstruction)
	inbound := &engine.InboundRequest{
		WireProtocol:     ProtocolGoogleGemini,
		Model:            model,
		SessionID:        extractSessionID(r),
		Messages:         convertedMsgs,
		Stream:           stream,
		ToolChoice:       parseGeminiToolChoice(req.ToolConfig),
		RequestToolNames: geminiToolNames(req.Tools),
	}
	if meta != nil {
		meta.SessionID = inbound.SessionID
	}

	resp, err := h.Engine.ProcessRequestContext(r.Context(), inbound)
	if err != nil {
		if meta != nil {
			meta.Error = err.Error()
		}
		if ce := engine.AsChaosError(err); ce != nil {
			if ce.Connection != "" {
				if !connectionFault(w, ce.Connection) {
					writeGeminiError(w, http.StatusBadGateway, "UNAVAILABLE", "connection fault could not be delivered")
				}
				return
			}
			if ra, ok := chaosRetryAfter(ce); ok {
				w.Header().Set("Retry-After", ra)
			}
			writeGeminiError(w, ce.StatusCode, geminiStatusFor(ce.StatusCode), ce.Message)
			return
		}
		if se := engine.AsStrictToolError(err); se != nil {
			writeGeminiStrictError(w, se)
			return
		}
		status := engineErrorStatus(err)
		writeGeminiError(w, status, geminiStatusFor(status), err.Error())
		return
	}

	// Stamp the matched agent + scenario onto the request meta so the
	// InteractionCapture middleware records the real agent name and scenario.
	if meta != nil {
		meta.AgentName = resp.AgentName
		meta.Model = model
		meta.ScenarioName = resp.ScenarioName
		meta.ToolCallsCount = len(resp.ToolCalls)
	}

	setHallucinationHeader(w, resp)
	setToolErrorsHeader(w, resp)
	setStrictViolationHeader(w, resp)
	setImageCountHeader(w, imageCount)

	// Count prompt tokens off the already-flattened inbound.Messages (the system
	// instruction is prepended there) rather than re-extracting req.Contents
	// (PERF-19, matching the OpenAI/Anthropic twins).
	promptTokens := sumMessageTokens(inbound.Messages)
	candidateTokens := EstimateTokens(resp.Content)

	// streamGenerateContent has two wire modes: with ?alt=sse it returns a
	// text/event-stream; WITHOUT alt=sse the real API returns a streamed JSON
	// array of GenerateContentResponse objects (application/json).
	if stream {
		engine.RequestMetaFromContext(r.Context()).SetStreamUsage(model, promptTokens, candidateTokens)
	}
	if stream && r.URL.Query().Get("alt") == "sse" {
		tenantID := engine.TenantIDFromContext(r.Context())
		agent := h.Engine.Registry.GetByModelForTenant(model, tenantID)
		if agent == nil {
			agents := h.Engine.Registry.ListForTenant(tenantID)
			if len(agents) == 1 {
				agent = agents[0]
			}
		}
		var streamCfg *types.StreamingConfig
		if agent != nil {
			streamCfg = agent.Spec.Behavior.Streaming
		}
		if err := streaming.StreamGemini(r.Context(), w, resp, streamCfg, promptTokens, candidateTokens); err != nil {
			return
		}
		return
	}

	full := formatGeminiResponse(resp, model, promptTokens, candidateTokens)
	if stream {
		// Non-SSE streamGenerateContent: a JSON array of GenerateContentResponse.
		writeJSON(w, http.StatusOK, []*GeminiResponse{full})
		return
	}
	writeJSON(w, http.StatusOK, full)
}

// --- Conversion Helpers ---

// convertGeminiContents flattens the wire contents to engine messages and
// returns the total number of image parts across them (A-05), the same
// contract as convertOpenAIMessages and convertAnthropicMessages. The
// per-message count is carried out-of-band on RequestMessage.ImageCount, so
// the flattened text stays free of markers.
func convertGeminiContents(contents []GeminiContent, system *GeminiContent) ([]engine.RequestMessage, int) {
	// Pre-size for the worst case (every content + an optional system prepend)
	// so the append loop never grows the slice (PERF-15).
	result := make([]engine.RequestMessage, 0, len(contents)+1)
	totalImages := 0

	if system != nil {
		if text := joinGeminiParts(system.Parts); text != "" {
			result = append(result, engine.RequestMessage{Role: "system", Content: text})
		}
	}

	for _, c := range contents {
		// Gemini uses "model" for the assistant turn; normalize so scenario
		// matching and turn counting line up with the other adapters.
		role := c.Role
		switch role {
		case "model":
			role = "assistant"
		case "":
			// Role is optional on the wire and defaults to the user (Google's
			// own REST quickstart omits it); left empty, the engine found no
			// user turn and rejected the request (review E-05).
			role = "user"
		}
		imgCount := geminiImageParts(c.Parts)
		totalImages += imgCount
		// An image-only turn keeps a non-zero ImageCount so the engine does
		// not reject it as empty.
		rm := engine.RequestMessage{Role: role, Content: joinGeminiParts(c.Parts), ImageCount: imgCount}
		// Convergence-guard signals (round-9): a functionResponse part in ANY
		// role (older clients use role:"function") marks a tool-result turn;
		// functionCall parts are the echoed fingerprint material.
		for _, p := range c.Parts {
			if p.FunctionResponse != nil {
				rm.IsToolResult = true
				// Gemini has no call ids — results reference calls by NAME,
				// so the name is the round-trip id material (round-11).
				if p.FunctionResponse.Name != "" {
					rm.ToolResultIDs = append(rm.ToolResultIDs, p.FunctionResponse.Name)
				}
			}
			if p.FunctionCall != nil {
				rm.ToolCalls = append(rm.ToolCalls, engine.EchoedToolCall{
					ID: p.FunctionCall.Name, Name: p.FunctionCall.Name, Arguments: p.FunctionCall.Args})
			}
		}
		result = append(result, rm)
	}
	return result, totalImages
}

// geminiToolNames flattens the request's declared function names — the set
// allowedFunctionNames-style forcing is validated against (round-11).
func geminiToolNames(tools []GeminiToolDeclaration) []string {
	var names []string
	for _, t := range tools {
		for _, d := range t.FunctionDeclarations {
			if d.Name != "" {
				names = append(names, d.Name)
			}
		}
	}
	return names
}

// parseGeminiToolChoice maps functionCallingConfig into the engine's
// provider-neutral contract: ANY = constrained to function calls only
// (optionally limited to allowedFunctionNames — a single entry forces that
// exact function), NONE = no function calls.
func parseGeminiToolChoice(tc *GeminiToolConfig) engine.ToolChoice {
	var out engine.ToolChoice
	if tc == nil || tc.FunctionCallingConfig == nil {
		return out
	}
	fc := tc.FunctionCallingConfig
	switch fc.Mode {
	case "NONE":
		out.None = true
	case "ANY":
		out.Required = true
		out.AllowedNames = fc.AllowedFunctionNames
		if len(fc.AllowedFunctionNames) == 1 {
			out.Name = fc.AllowedFunctionNames[0]
		}
	}
	return out
}

func joinGeminiParts(parts []GeminiPart) string {
	var out []string
	for _, p := range parts {
		if p.Text != "" {
			out = append(out, p.Text)
		}
		// Surface tool-result CONTENT so scenario matching sees tool-result
		// follow-up turns (mirrors the Anthropic tool_result flattening). The
		// tool NAME is deliberately excluded (round-9 R9-4): tools are named
		// after their trigger keyword almost universally (get_weather /
		// "weather"), so injecting the name re-fired the same scenario on
		// every follow-up and the loop never converged.
		if p.FunctionResponse != nil && len(p.FunctionResponse.Response) > 0 {
			if b, err := json.Marshal(p.FunctionResponse.Response); err == nil {
				out = append(out, string(b))
			}
		}
	}
	return strings.Join(out, " ")
}

func formatGeminiResponse(resp *engine.Response, model string, promptTokens, candidateTokens int) *GeminiResponse {
	parts := []GeminiPart{} // an array on the wire, never null (review E-03)
	if resp.Content != "" {
		parts = append(parts, GeminiPart{Text: resp.Content})
	}
	// Refusal surfaces as a text part (Gemini has no structured refusal field).
	if resp.Refusal != "" {
		parts = append(parts, GeminiPart{Text: resp.Refusal})
	}
	for _, tc := range resp.ToolCalls {
		parts = append(parts, GeminiPart{
			FunctionCall: &GeminiFunctionCall{Name: tc.Name, Args: tc.ArgumentsObject()},
		})
	}

	// Scenario-forced finish reason (e.g. "length" -> MAX_TOKENS) wins (FB-03).
	finishReason := "STOP"
	if resp.FinishReason != "" {
		finishReason = streaming.GeminiFinishReason(resp.FinishReason)
	} else if resp.Refusal != "" {
		finishReason = "SAFETY"
	}

	return &GeminiResponse{
		Candidates: []GeminiCandidate{{
			Content:      GeminiContent{Role: "model", Parts: parts},
			FinishReason: finishReason,
			Index:        0,
		}},
		UsageMetadata: GeminiUsageMetadata{
			PromptTokenCount:     promptTokens,
			CandidatesTokenCount: candidateTokens,
			TotalTokenCount:      promptTokens + candidateTokens,
		},
		ModelVersion: model,
	}
}

// geminiError is Gemini's error envelope ({"error":{"code","message","status"}}).
type geminiError struct {
	Error geminiErrorBody `json:"error"`
}

type geminiErrorBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Status  string `json:"status"`
}

func writeGeminiError(w http.ResponseWriter, code int, status, message string) {
	writeJSON(w, code, geminiError{Error: geminiErrorBody{Code: code, Message: message, Status: status}})
}

// geminiStatusFor maps an HTTP status to Gemini's canonical status string.
func geminiStatusFor(code int) string {
	switch code {
	case http.StatusBadRequest:
		return "INVALID_ARGUMENT"
	case http.StatusUnauthorized:
		return "UNAUTHENTICATED"
	case http.StatusForbidden:
		return "PERMISSION_DENIED"
	case http.StatusNotFound:
		return "NOT_FOUND"
	case http.StatusTooManyRequests:
		return "RESOURCE_EXHAUSTED"
	case http.StatusServiceUnavailable:
		return "UNAVAILABLE"
	case http.StatusGatewayTimeout:
		return "DEADLINE_EXCEEDED"
	default:
		return "INTERNAL"
	}
}

// geminiCountTokensRequest is the :countTokens body: either bare contents or a
// full generateContentRequest.
type geminiCountTokensRequest struct {
	Contents               []GeminiContent `json:"contents"`
	GenerateContentRequest *GeminiRequest  `json:"generateContentRequest,omitempty"`
}

// handleCountTokens answers :countTokens with an estimate and no engine call:
// counting tokens neither generates a response nor advances a conversation.
func (h *GeminiHandler) handleCountTokens(w http.ResponseWriter, r *http.Request) {
	var req geminiCountTokensRequest
	if err := decodeJSONBody(r, &req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeGeminiError(w, http.StatusRequestEntityTooLarge, "INVALID_ARGUMENT", "request body too large")
			return
		}
		writeGeminiError(w, http.StatusBadRequest, "INVALID_ARGUMENT", fmt.Sprintf("invalid JSON: %s", err))
		return
	}
	defer r.Body.Close()
	contents := req.Contents
	var system *GeminiContent
	if req.GenerateContentRequest != nil {
		contents = append(contents, req.GenerateContentRequest.Contents...)
		system = req.GenerateContentRequest.SystemInstruction
	}
	total := 0
	if system != nil {
		total += EstimateTokens(joinGeminiParts(system.Parts))
	}
	for _, c := range contents {
		total += EstimateTokens(joinGeminiParts(c.Parts))
	}
	writeJSON(w, http.StatusOK, map[string]int{"totalTokens": total})
}
