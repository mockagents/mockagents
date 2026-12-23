package recording

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// maxDecompressedBody caps the size of a gunzipped vcr body. It is tied to
// MaxCassetteLine so a decompressed body can never exceed what Load can read
// back (a too-large body is skipped per-interaction rather than producing an
// unreadable cassette), and it also bounds decompression bombs.
const maxDecompressedBody = MaxRecordedResponseBytes

var errImportInputTooLarge = fmt.Errorf("import input exceeds %d bytes", MaxCassetteBytes)

// boundedImportReader makes parser input finite without first copying the
// complete artifact. Once the exact allowance is consumed it probes one byte
// to distinguish EOF from an oversized source and returns an explicit error.
type boundedImportReader struct {
	r         io.Reader
	remaining int64
}

func newBoundedImportReader(r io.Reader) *boundedImportReader {
	return &boundedImportReader{r: r, remaining: MaxCassetteBytes}
}

func (r *boundedImportReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.remaining == 0 {
		var probe [1]byte
		n, err := r.r.Read(probe[:])
		if n > 0 {
			return 0, errImportInputTooLarge
		}
		return 0, err
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.r.Read(p)
	r.remaining -= int64(n)
	return n, err
}

// llmPaths is the default set of endpoints the importer keeps — the request
// shapes MockAgents actually replays. Use AllInteractions to import everything.
var llmPaths = map[string]bool{
	"/v1/chat/completions": true,
	"/v1/messages":         true,
	"/v1/embeddings":       true,
	"/v1/responses":        true,
	"/v1/moderations":      true,
}

// LLMPaths returns the endpoints in llmPaths, sorted. The record and replay
// servers mount exactly these, so every interaction an import keeps by default
// is reachable on replay instead of 404ing at the mux.
func LLMPaths() []string {
	out := make([]string, 0, len(llmPaths))
	for p := range llmPaths {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// sensitiveHeaderSubstrings / sensitiveHeaderExact decide which headers are
// dropped from imported interactions so a cassette converted from someone's
// vcrpy recording never carries a live credential. Substring matching catches
// provider-specific names like x-goog-api-key, x-amz-security-token, and
// x-auth-token that an exact allowlist would miss.
var sensitiveHeaderSubstrings = []string{"auth", "api-key", "api_key", "apikey", "token", "secret", "cookie", "password"}

var sensitiveHeaderExact = map[string]bool{
	"openai-organization": true,
	"openai-project":      true,
}

func isSensitiveHeader(name string) bool {
	l := strings.ToLower(name)
	if sensitiveHeaderExact[l] {
		return true
	}
	for _, s := range sensitiveHeaderSubstrings {
		if strings.Contains(l, s) {
			return true
		}
	}
	return false
}

// ImportVCROpts controls VCR import behavior.
type ImportVCROpts struct {
	// AllInteractions imports every interaction, not just POSTs to known LLM
	// paths.
	AllInteractions bool
}

// ImportResult summarizes an import run for the CLI to report.
type ImportResult struct {
	Imported    int
	Skipped     int
	SkipReasons []string
}

// vcr* mirror the vcrpy YAML cassette serialization.
type vcrCassette struct {
	Interactions []vcrInteraction `yaml:"interactions"`
}

// vcrDecodeBudget is shared by every request and response body in one import.
// It bounds the decoded representations retained alongside the already-bounded
// raw YAML tree, including bodies belonging to interactions later skipped.
type vcrDecodeBudget struct {
	limit     int64
	remaining int64
}

func newVCRDecodeBudget(limit int64) *vcrDecodeBudget {
	if limit < 0 {
		limit = 0
	}
	return &vcrDecodeBudget{limit: limit, remaining: limit}
}

func (b *vcrDecodeBudget) bodyAllowance() int64 {
	if b.remaining < MaxRecordedResponseBytes {
		return b.remaining
	}
	return MaxRecordedResponseBytes
}

func (b *vcrDecodeBudget) reserve(size int) error {
	if size > MaxRecordedResponseBytes {
		return fmt.Errorf("body exceeds %d bytes", MaxRecordedResponseBytes)
	}
	if int64(size) > b.remaining {
		return b.exceededError("decoded body")
	}
	b.remaining -= int64(size)
	return nil
}

func (b *vcrDecodeBudget) exceededError(subject string) error {
	return fmt.Errorf("%s exceeds remaining VCR body decode budget of %d bytes", subject, b.limit)
}

func (b *vcrDecodeBudget) allowanceExceededError(subject string) error {
	if b.bodyAllowance() < MaxRecordedResponseBytes {
		return b.exceededError(subject)
	}
	return fmt.Errorf("%s exceeds %d byte body limit", subject, MaxRecordedResponseBytes)
}

// vcrCassetteDecoder carries the importer-scoped body budget through yaml.v3's
// node callbacks without global state, so concurrent imports remain isolated.
type vcrCassetteDecoder struct {
	cassette *vcrCassette
	budget   *vcrDecodeBudget
}

// UnmarshalYAML rejects an oversized interactions sequence before allocating
// and decoding one vcrInteraction struct per entry. The outer bounded reader
// separately limits the YAML parser's raw source representation.
func (d *vcrCassetteDecoder) UnmarshalYAML(node *yaml.Node) error {
	c := d.cassette
	if node.Kind == yaml.ScalarNode && node.Tag == "!!null" {
		return nil
	}
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("vcr cassette root must be a mapping")
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value != "interactions" {
			continue
		}
		seq := node.Content[i+1]
		if seq.Kind == yaml.AliasNode {
			seq = seq.Alias
		}
		if seq == nil || (seq.Kind == yaml.ScalarNode && seq.Tag == "!!null") {
			c.Interactions = nil
			continue
		}
		if seq.Kind != yaml.SequenceNode {
			return fmt.Errorf("vcr cassette interactions must be a sequence")
		}
		if len(seq.Content) > MaxCassetteInteractions {
			return fmt.Errorf("vcr cassette has more than %d interactions", MaxCassetteInteractions)
		}
		c.Interactions = make([]vcrInteraction, len(seq.Content))
		for j, interactionNode := range seq.Content {
			decoder := vcrInteractionDecoder{
				interaction: &c.Interactions[j],
				budget:      d.budget,
			}
			if err := interactionNode.Decode(&decoder); err != nil {
				return err
			}
		}
	}
	return nil
}

type vcrInteraction struct {
	Request  vcrRequest  `yaml:"request"`
	Response vcrResponse `yaml:"response"`
}

// yamlBodyNode defers body decoding until vcrInteractionDecoder can supply the
// shared import budget. All fixed-size fields retain yaml.v3's normal decoding.
type yamlBodyNode struct {
	node *yaml.Node
}

func (n *yamlBodyNode) UnmarshalYAML(node *yaml.Node) error {
	n.node = node
	return nil
}

type rawVCRInteraction struct {
	Request struct {
		Method  string              `yaml:"method"`
		URI     string              `yaml:"uri"`
		Body    yamlBodyNode        `yaml:"body"`
		Headers map[string][]string `yaml:"headers"`
	} `yaml:"request"`
	Response struct {
		Status  vcrStatus           `yaml:"status"`
		Headers map[string][]string `yaml:"headers"`
		Body    yamlBodyNode        `yaml:"body"`
	} `yaml:"response"`
}

type vcrInteractionDecoder struct {
	interaction *vcrInteraction
	budget      *vcrDecodeBudget
}

func (d *vcrInteractionDecoder) UnmarshalYAML(node *yaml.Node) error {
	var raw rawVCRInteraction
	if err := node.Decode(&raw); err != nil {
		return err
	}
	d.interaction.Request = vcrRequest{
		Method:  raw.Request.Method,
		URI:     raw.Request.URI,
		Body:    decodeVCRBody(raw.Request.Body.node, d.budget),
		Headers: raw.Request.Headers,
	}
	d.interaction.Response = vcrResponse{
		Status:  raw.Response.Status,
		Headers: raw.Response.Headers,
		Body:    decodeVCRBody(raw.Response.Body.node, d.budget),
	}
	return nil
}

type vcrRequest struct {
	Method  string              `yaml:"method"`
	URI     string              `yaml:"uri"`
	Body    vcrBody             `yaml:"body"`
	Headers map[string][]string `yaml:"headers"`
}

type vcrResponse struct {
	Status  vcrStatus           `yaml:"status"`
	Headers map[string][]string `yaml:"headers"`
	Body    vcrBody             `yaml:"body"`
}

type vcrStatus struct {
	Code    int    `yaml:"code"`
	Message string `yaml:"message"`
}

// vcrBody decodes the three vcrpy body shapes: a plain scalar string, a
// {string: ...} map, or a {base64_string: ...} map (which may be gzip'd).
type vcrBody struct {
	Raw     string // decoded, decompressed payload
	Present bool
	err     error // a fatal decode error (e.g. decompression bomb)
}

func (b *vcrBody) setRaw(raw string, budget *vcrDecodeBudget) {
	if err := budget.reserve(len(raw)); err != nil {
		b.err = err
		return
	}
	b.Raw, b.Present = raw, true
}

func (b *vcrBody) setRawBytes(raw []byte, budget *vcrDecodeBudget) {
	if err := budget.reserve(len(raw)); err != nil {
		b.err = err
		return
	}
	b.Raw, b.Present = string(raw), true
}

func decodeVCRBody(node *yaml.Node, budget *vcrDecodeBudget) vcrBody {
	var b vcrBody
	if node == nil {
		return b
	}
	for node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	switch node.Kind {
	case yaml.ScalarNode:
		// `body: '...'` or `body:` (null tag → empty).
		if node.Tag == "!!null" {
			return b
		}
		b.setRaw(node.Value, budget)
		return b
	case yaml.MappingNode:
		if value, ok := yamlMappingValue(node, "string"); ok {
			s, ok := yamlScalarString(value)
			if !ok {
				b.err = fmt.Errorf("body.string is not a scalar")
				return b
			}
			b.setRaw(s, budget)
			return b
		}
		if value, ok := yamlMappingValue(node, "base64_string"); ok {
			s, ok := yamlScalarString(value)
			if !ok {
				b.err = fmt.Errorf("body.base64_string is not a scalar")
				return b
			}
			raw, err := decodeBase64Body(s, budget)
			if err != nil {
				b.err = err
				return b
			}
			b.setRawBytes(raw, budget)
			return b
		}
		// Inline parsed-JSON body: re-encode to JSON so it imports and (after
		// HashRequest canonicalization) hash-matches a client sending the same
		// body. Preflight the generic YAML decode against the remaining budget;
		// yaml.Node already holds the bounded source, but map decoding creates a
		// second variable-size representation before json.Marshal can enforce the
		// final body limit.
		if err := checkInlineYAMLDecodeSize(node, budget.bodyAllowance()); err != nil {
			b.err = budget.allowanceExceededError("inline body")
			return b
		}
		var m map[string]any
		if err := node.Decode(&m); err != nil {
			b.err = fmt.Errorf("decoding body mapping: %w", err)
			return b
		}
		jb, err := json.Marshal(m)
		if err != nil {
			b.err = fmt.Errorf("re-encoding inline body to JSON: %w", err)
			return b
		}
		b.setRawBytes(jb, budget)
		return b
	default:
		return b
	}
}

func yamlMappingValue(node *yaml.Node, name string) (*yaml.Node, bool) {
	var value *yaml.Node
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i]
		for key.Kind == yaml.AliasNode && key.Alias != nil {
			key = key.Alias
		}
		if key.Kind == yaml.ScalarNode && key.Value == name {
			value = node.Content[i+1]
		}
	}
	return value, value != nil
}

func yamlScalarString(node *yaml.Node) (string, bool) {
	for node != nil && node.Kind == yaml.AliasNode && node.Alias != nil {
		node = node.Alias
	}
	if node == nil || node.Kind != yaml.ScalarNode {
		return "", false
	}
	// yaml.v3 has already resolved quoted and plain text to !!str. Reject
	// numeric, boolean, null, binary, and custom tags without another
	// variable-size Decode allocation.
	if node.Tag == "!!str" {
		return node.Value, true
	}
	return "", false
}

// checkInlineYAMLDecodeSize conservatively accounts for strings and container
// allocations before decoding an inline body into map[string]any. JSON output
// is still charged at its exact size by setRawBytes.
func checkInlineYAMLDecodeSize(node *yaml.Node, limit int64) error {
	const (
		nodeOverhead         = int64(64)
		maxJSONByteExpansion = int64(6) // one control byte can become a six-byte JSON escape
	)
	remaining := limit
	active := make(map[*yaml.Node]bool)
	var walk func(*yaml.Node) error
	walk = func(current *yaml.Node) error {
		if current == nil {
			return nil
		}
		if current.Kind == yaml.AliasNode {
			current = current.Alias
			if current == nil {
				return nil
			}
		}
		if active[current] {
			return fmt.Errorf("cyclic YAML alias")
		}
		valueBytes := int64(len(current.Value))
		if nodeOverhead > remaining || valueBytes > (remaining-nodeOverhead)/maxJSONByteExpansion {
			return fmt.Errorf("inline body decode exceeds %d bytes", limit)
		}
		cost := nodeOverhead + valueBytes*maxJSONByteExpansion
		remaining -= cost
		active[current] = true
		defer delete(active, current)
		for _, child := range current.Content {
			if err := walk(child); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(node)
}

// decodeBase64Body base64-decodes a vcr body and gunzips it when it carries the
// gzip magic. Both variable-size decodes stop at the lesser of the per-body
// limit and the remaining importer-scoped budget before retaining output.
func decodeBase64Body(enc string, budget *vcrDecodeBudget) ([]byte, error) {
	enc = strings.TrimSpace(enc)
	allowance := budget.bodyAllowance()
	decoder := base64.NewDecoder(base64.StdEncoding, strings.NewReader(enc))
	data, err := io.ReadAll(io.LimitReader(decoder, allowance+1))
	if err != nil {
		return nil, fmt.Errorf("base64: %w", err)
	}
	if int64(len(data)) > allowance {
		if allowance < MaxRecordedResponseBytes {
			return nil, budget.exceededError("base64 body")
		}
		return nil, fmt.Errorf("base64 body exceeds %d decoded bytes", MaxRecordedResponseBytes)
	}
	if len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b {
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("gzip: %w", err)
		}
		defer gz.Close()
		// +1 so we can detect an over-limit body rather than silently truncating.
		out, err := io.ReadAll(io.LimitReader(gz, allowance+1))
		if err != nil {
			return nil, fmt.Errorf("gunzip: %w", err)
		}
		if int64(len(out)) > allowance {
			if allowance < maxDecompressedBody {
				return nil, budget.exceededError("decompressed body")
			}
			return nil, fmt.Errorf("decompressed body exceeds %d bytes (possible decompression bomb)", maxDecompressedBody)
		}
		return out, nil
	}
	return data, nil
}

// ImportVCR parses a vcrpy YAML cassette and returns MockAgents interactions.
// Hashes are left blank for AppendAll to assign. A malformed cassette is a hard
// error; an individual interaction that cannot be imported is skipped with a
// reason.
func ImportVCR(r io.Reader, opts ImportVCROpts) ([]*Interaction, ImportResult, error) {
	return importVCRWithDecodeBudget(r, opts, MaxCassetteBytes)
}

func importVCRWithDecodeBudget(r io.Reader, opts ImportVCROpts, decodedBodyLimit int64) ([]*Interaction, ImportResult, error) {
	var cass vcrCassette
	budget := newVCRDecodeBudget(decodedBodyLimit)
	target := vcrCassetteDecoder{cassette: &cass, budget: budget}
	dec := yaml.NewDecoder(newBoundedImportReader(r))
	if err := dec.Decode(&target); err != nil {
		if err == io.EOF {
			return nil, ImportResult{}, nil // empty file: nothing to import
		}
		if errors.Is(err, errImportInputTooLarge) {
			return nil, ImportResult{}, errImportInputTooLarge
		}
		return nil, ImportResult{}, fmt.Errorf("parsing vcr cassette: %w", err)
	}
	if len(cass.Interactions) > MaxCassetteInteractions {
		return nil, ImportResult{}, fmt.Errorf("vcr cassette has more than %d interactions", MaxCassetteInteractions)
	}

	var out []*Interaction
	var res ImportResult
	var importedBytes int64
	for i, vi := range cass.Interactions {
		method := strings.ToUpper(strings.TrimSpace(vi.Request.Method))
		path, err := uriToPath(vi.Request.URI)
		if err != nil {
			res.Skipped++
			res.SkipReasons = append(res.SkipReasons, fmt.Sprintf("interaction %d: bad uri %q: %v", i, vi.Request.URI, err))
			continue
		}
		if vi.Request.Body.err != nil {
			res.Skipped++
			res.SkipReasons = append(res.SkipReasons, fmt.Sprintf("interaction %d: request body: %v", i, vi.Request.Body.err))
			continue
		}
		if vi.Response.Body.err != nil {
			res.Skipped++
			res.SkipReasons = append(res.SkipReasons, fmt.Sprintf("interaction %d: response body: %v", i, vi.Response.Body.err))
			continue
		}
		if !opts.AllInteractions && (method != "POST" || !llmPaths[path]) {
			res.Skipped++
			res.SkipReasons = append(res.SkipReasons, fmt.Sprintf("interaction %d: %s %s — not a POST to a known LLM path (use --all to include)", i, method, path))
			continue
		}
		// A non-JSON body on an LLM request path is almost always a
		// mis-decoded (still-compressed or truncated) vcr entry rather than a
		// real request. Skip it with a reason instead of importing an
		// interaction no client will ever match.
		if vi.Request.Body.Present && !json.Valid([]byte(vi.Request.Body.Raw)) {
			res.Skipped++
			res.SkipReasons = append(res.SkipReasons, fmt.Sprintf("interaction %d: non-JSON request body cannot be replay-matched — skipping", i))
			continue
		}

		// A non-JSON response body is wrapped with its encoding rather than
		// blindly quoted, so replay serves the original bytes back (M-28).
		reqRaw, reqEnc := bodyToRawMessage(vi.Request.Body)
		respRaw, respEnc := bodyToRawMessage(vi.Response.Body)
		it := &Interaction{
			Method:               method,
			Path:                 path,
			RequestHeaders:       flattenHeaders(vi.Request.Headers),
			RequestBody:          reqRaw,
			RequestBodyEncoding:  reqEnc,
			ResponseStatus:       statusOr(vi.Response.Status.Code, 200),
			ResponseHeaders:      flattenHeaders(vi.Response.Headers),
			ResponseBody:         respRaw,
			ResponseBodyEncoding: respEnc,
		}
		lineSize, err := importedInteractionLineSize(it)
		if err != nil {
			res.Skipped++
			res.SkipReasons = append(res.SkipReasons, fmt.Sprintf("interaction %d: serialized interaction: %v — skipping", i, err))
			continue
		}
		if lineSize > MaxCassetteBytes-importedBytes {
			return nil, res, fmt.Errorf("imported interactions exceed %d byte cassette limit", MaxCassetteBytes)
		}
		out = append(out, it)
		importedBytes += lineSize
		res.Imported++
	}
	return out, res, nil
}

// uriToPath extracts the URL path from a full vcr request URI. The query string
// is dropped because HashRequest (and replay) key on r.URL.Path only. The path
// must be absolute — a relative/scheme-less URI yields a path no real client
// (which always sends a leading-slash absolute path) could hash-match, so it is
// rejected (and skipped per-interaction).
func uriToPath(uri string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(uri))
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(u.Path, "/") {
		return "", fmt.Errorf("non-absolute path %q (relative or scheme-less uri?)", u.Path)
	}
	return u.Path, nil
}

// flattenHeaders turns vcrpy's list-valued headers into single-valued ones and
// drops credential-bearing headers so an imported cassette is safe to commit.
func flattenHeaders(h map[string][]string) map[string]string {
	if len(h) == 0 {
		return nil
	}
	out := make(map[string]string, len(h))
	for k, vs := range h {
		// Bodies are stored decoded, so the original framing (gzip
		// Content-Encoding, compressed Content-Length) no longer applies.
		if isSensitiveHeader(k) || isFramingHeader(k) || len(vs) == 0 {
			continue
		}
		out[k] = vs[0]
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// bodyToRawMessage stores a JSON body verbatim (so its hash matches a client
// sending the same body) and wraps a non-JSON body as a JSON string so the
// cassette file stays valid. Non-JSON request bodies therefore won't hash-match
// a raw client send — an accepted limitation for --all of non-LLM traffic.
func bodyToRawMessage(b vcrBody) (json.RawMessage, string) {
	if !b.Present || b.Raw == "" {
		return nil, BodyEncodingJSON
	}
	return EncodeBody([]byte(b.Raw))
}

func statusOr(code, def int) int {
	if code == 0 {
		return def
	}
	return code
}
