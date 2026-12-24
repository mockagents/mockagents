package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mockagents/mockagents/demo/agent-playground/internal/config"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/retry"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/router"
	"github.com/mockagents/mockagents/demo/agent-playground/internal/tools"
)

func load(t *testing.T) *config.Config {
	t.Helper()
	c, err := config.Load("../../config/playground.json", tools.NewRegistry().Names())
	if err != nil {
		t.Fatalf("default config must be valid: %v", err)
	}
	return c
}

func TestDefaultConfigIsValidAndComplete(t *testing.T) {
	c := load(t)
	if len(c.Agents) != 23 {
		t.Errorf("agents = %d, want 23", len(c.Agents))
	}
	for _, a := range c.Agents {
		for _, m := range a.Models {
			if _, ok := c.Pricing[m.Model]; !ok {
				t.Errorf("agent %s model %s has no price", a.Name, m.Model)
			}
		}
	}
}

func TestUnknownFieldsAreRejected(t *testing.T) {
	_, err := config.Parse([]byte(`{"defaults":{"retyr":{}}}`), nil)
	if err == nil || !strings.Contains(err.Error(), "retyr") {
		t.Fatalf("typo must be rejected, got %v", err)
	}
}

func TestValidationFieldErrors(t *testing.T) {
	c := load(t)
	c.Defaults.Retry.MaxRetries = 6
	c.Defaults.Review.TimeoutMS = c.Defaults.RunTimeoutMS
	c.Agents[0].Tier = "xl"
	c.Agents[1].Tools = []string{"rm_rf"}
	err := c.Validate(tools.NewRegistry().Names())
	var ve *config.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want ValidationError, got %v", err)
	}
	paths := map[string]bool{}
	for _, f := range ve.Fields {
		paths[f.Path] = true
	}
	for _, p := range []string{"defaults.retry", "defaults.review.timeout_ms", "agents[0].tier", "agents[1].tools"} {
		if !paths[p] {
			t.Errorf("missing field error for %s (got %v)", p, ve.Fields)
		}
	}
}

func TestWatchdogStallMustExceedLongestSilentWait(t *testing.T) {
	c := load(t)
	c.Defaults.AttemptTimeoutMS = 300_000
	err := c.Validate(tools.NewRegistry().Names())
	if err == nil || !strings.Contains(err.Error(), "workflows.watchdog_stall_ms") {
		t.Fatalf("a 300 s attempt timeout with a 120 s stall limit must be rejected, got %v", err)
	}
	c.Workflows.WatchdogStallMS = 310_000
	if err := c.Validate(tools.NewRegistry().Names()); err != nil {
		t.Fatalf("raising the stall limit should fix it: %v", err)
	}
}

func TestStoreUpdateIsAtomic(t *testing.T) {
	s := config.NewStore(load(t), tools.NewRegistry().Names())
	_, v1 := s.Get()
	_, _, err := s.Update(func(c *config.Config) error {
		c.Router.EscalationThreshold = 0.9
		c.Defaults.Retry.MaxRetries = 99 // invalid: whole update must be discarded
		return nil
	})
	if err == nil {
		t.Fatal("expected a validation error")
	}
	cur, v2 := s.Get()
	if v2 != v1 || cur.Router.EscalationThreshold != 0.6 {
		t.Fatalf("invalid update leaked: version %d->%d threshold %v", v1, v2, cur.Router.EscalationThreshold)
	}
	if _, v3, err := s.Update(func(c *config.Config) error { c.Router.EscalationThreshold = 0.9; return nil }); err != nil || v3 != v1+1 {
		t.Fatalf("valid update: v=%d err=%v", v3, err)
	}
	if reset, _ := s.Reset(); reset.Router.EscalationThreshold != 0.6 {
		t.Fatal("reset should restore the startup config")
	}
}

func TestRouting(t *testing.T) {
	c := load(t)
	summarizer, _ := c.Agent("summarizer")
	planner, _ := c.Agent("planner")
	writer, _ := c.Agent("reply-writer")

	d, _ := router.Route(c, summarizer, "")
	if d.Tier != "slm" || d.Model.Model != "slm-summarizer" {
		t.Errorf("summarize role -> slm, got %+v", d)
	}
	d, _ = router.Route(c, planner, "")
	if d.Tier != "llm" {
		t.Errorf("plan role -> llm, got %+v", d)
	}
	d, _ = router.Route(c, summarizer, "llm")
	if d.Tier != "llm" || !d.Override {
		t.Errorf("caller override -> llm, got %+v", d)
	}
	summarizer.Tier = "llm"
	d, _ = router.Route(c, summarizer, "")
	if d.Tier != "llm" || !strings.Contains(d.Reason, "pinned") {
		t.Errorf("pinned tier, got %+v", d)
	}
	d, _ = router.Route(c, writer, "llm")
	if d.Tier != "slm" || !strings.Contains(d.Reason, "not configured") {
		t.Errorf("missing tier falls back to the other one, got %+v", d)
	}
	if esc, ok := router.Escalate(summarizer, "guard"); !ok || esc.Model.Model != "llm-summarizer" {
		t.Errorf("escalate: %+v %v", esc, ok)
	}
	if _, ok := router.Escalate(writer, "x"); ok {
		t.Error("an SLM-only agent cannot escalate")
	}
}

// TestValidateBounds checks each rule at the first value outside its range,
// and that the reported path points at the offending field.
func TestValidateBounds(t *testing.T) {
	ptr := func(f float64) *float64 { return &f }
	for _, tc := range []struct {
		path, msg string
		mutate    func(c *config.Config)
	}{
		{"defaults.attempt_timeout_ms", "between 100", func(c *config.Config) { c.Defaults.AttemptTimeoutMS = 99 }},
		{"defaults.run_timeout_ms", "between 1000", func(c *config.Config) { c.Defaults.RunTimeoutMS = 24*3600*1000 + 1 }},
		{"defaults.max_tool_turns", "between 1 and 20", func(c *config.Config) { c.Defaults.MaxToolTurns = 21 }},
		{"defaults.review.mode", "manual or auto", func(c *config.Config) { c.Defaults.Review.Mode = "maybe" }},
		{"defaults.review.timeout_ms", "at least 1000", func(c *config.Config) { c.Defaults.Review.TimeoutMS = 999 }},
		{"defaults.review.on_timeout", "fail or approve", func(c *config.Config) { c.Defaults.Review.OnTimeout = "ignore" }},
		{"defaults.review.max_revisions", "between 0 and 5", func(c *config.Config) { c.Defaults.Review.MaxRevisions = 6 }},
		{"router.policy.dance", "unknown role", func(c *config.Config) { c.Router.Policy["dance"] = "llm" }},
		{"router.policy.plan", "slm or llm", func(c *config.Config) { c.Router.Policy["plan"] = "auto" }},
		{"router.escalation_threshold", "between 0 and 1", func(c *config.Config) { c.Router.EscalationThreshold = 1.01 }},
		{"workflows.arbitration_threshold", "between 0 and 1", func(c *config.Config) { c.Workflows.ArbitrationThreshold = -0.01 }},
		{"workflows.max_grounding_regenerations", "between 0 and 3", func(c *config.Config) { c.Workflows.MaxGroundingRegenerations = 4 }},
		{"workflows.watchdog_stall_ms", "at least 1000", func(c *config.Config) { c.Workflows.WatchdogStallMS = 0 }},
		{"agents[0].name", "kebab-case", func(c *config.Config) { c.Agents[0].Name = "Not OK" }},
		{"agents[1].name", "duplicate agent", func(c *config.Config) { c.Agents[1].Name = c.Agents[0].Name }},
		{"agents[0].role", "unknown role", func(c *config.Config) { c.Agents[0].Role = "dance" }},
		{"agents[0].models", "at least one", func(c *config.Config) { c.Agents[0].Models = nil }},
		{"agents[0].models.xl", "tier key", func(c *config.Config) { c.Agents[0].Models["xl"] = c.Agents[0].Models["llm"] }},
		{"agents[0].models.llm.provider", "must be one of", func(c *config.Config) { c.Agents[0].Models["llm"] = config.ModelRef{Provider: "acme", Model: "m"} }},
		{"agents[0].models.llm.model", "is required", func(c *config.Config) { c.Agents[0].Models["llm"] = config.ModelRef{Provider: "openai", Model: " "} }},
		{"agents[0].tier", `pinned tier "slm" has no model`, func(c *config.Config) { c.Agents[0].Tier = "slm" }},
		{"agents[0].fallback[1].model", "is required", func(c *config.Config) {
			c.Agents[0].Fallback = []config.ModelRef{{Provider: "openai", Model: "m"}, {Provider: "openai"}}
		}},
		{"agents[0].temperature", "between 0 and 2", func(c *config.Config) { c.Agents[0].Temperature = ptr(2.1) }},
		{"agents[0].max_tokens", "between 0 and 32000", func(c *config.Config) { c.Agents[0].MaxTokens = -1 }},
		{"agents[0].retry", "max_retries", func(c *config.Config) { c.Agents[0].Retry = &retry.Policy{MaxRetries: 6} }},
		{"agents[0].attempt_timeout_ms", "between 100", func(c *config.Config) { c.Agents[0].AttemptTimeoutMS = 1 }},
		{"agents[0].system_prompt", "at most 8000", func(c *config.Config) { c.Agents[0].SystemPrompt = strings.Repeat("x", 8001) }},
	} {
		c := load(t)
		tc.mutate(c)
		err := c.Validate(nil)
		var ve *config.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%s: err %v, want a ValidationError", tc.path, err)
			continue
		}
		found := false
		for _, f := range ve.Fields {
			found = found || f.Path == tc.path && strings.Contains(f.Message, tc.msg)
		}
		if !found {
			t.Errorf("%s (%s) not reported: %v", tc.path, tc.msg, ve.Fields)
		}
	}
}

// Per-agent timeouts count towards the watchdog's silent-wait floor.
func TestAgentOverridesRaiseTheSilentWait(t *testing.T) {
	c := load(t)
	c.Agents[0].AttemptTimeoutMS = 90_000
	c.Agents[1].Retry = &retry.Policy{MaxRetries: 1, MaxBackoffMS: 110_000}
	if got := c.LongestSilentWait(); got != 110_000 {
		t.Fatalf("LongestSilentWait = %d, want the largest agent override", got)
	}
	if err := c.Validate(nil); err != nil {
		t.Fatalf("110 s + 5 s margin fits a 120 s stall limit: %v", err)
	}
	c.Agents[1].Retry.MaxBackoffMS = 115_000
	if err := c.Validate(nil); err == nil || !strings.Contains(err.Error(), "watchdog_stall_ms") {
		t.Fatalf("115 s + 5 s margin does not: %v", err)
	}
}

func TestLoadReportsPathAndUpdateErrorsKeepVersion(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.json")
	if _, err := config.Load(missing, nil); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "nope.json") {
		t.Errorf("missing file: %v", err)
	}
	if _, err := config.Parse([]byte(`{}`), nil); err == nil {
		t.Error("an empty config is not valid")
	}
	s := config.NewStore(load(t), nil)
	boom := errors.New("boom")
	if _, v, err := s.Update(func(*config.Config) error { return boom }); !errors.Is(err, boom) || v != 1 {
		t.Errorf("Update = v%d, %v", v, err)
	}
}

func TestAgentNamesAreSorted(t *testing.T) {
	names := load(t).AgentNames()
	if len(names) != 23 || !slices.IsSorted(names) || !slices.Contains(names, "planner") {
		t.Errorf("names %v", names)
	}
}
