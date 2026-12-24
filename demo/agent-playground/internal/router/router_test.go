package router

import (
	"strings"
	"testing"

	"github.com/mockagents/mockagents/demo/agent-playground/internal/config"
)

// The policy and pinned-tier paths over the shipped config are covered in
// internal/config; these are the misconfiguration paths.
func TestRouteFallbacksAndErrors(t *testing.T) {
	slm := config.ModelRef{Provider: "openai", Model: "small"}
	llm := config.ModelRef{Provider: "openai", Model: "large"}
	cfg := &config.Config{Router: config.Router{Policy: map[string]string{"plan": "llm"}}}

	d, err := Route(cfg, config.Agent{Name: "a", Role: "chat", Tier: "auto", Models: map[string]config.ModelRef{"slm": slm, "llm": llm}}, "auto")
	if err != nil || d.Tier != "llm" || d.Model != llm || d.Override || !strings.Contains(d.Reason, `no policy for role "chat"`) {
		t.Errorf("a role without a policy defaults to llm: %+v %v", d, err)
	}
	d, err = Route(cfg, config.Agent{Name: "a", Role: "plan", Tier: "auto", Models: map[string]config.ModelRef{"slm": slm}}, "")
	if err != nil || d.Tier != "slm" || d.Model != slm || !strings.Contains(d.Reason, "llm tier not configured") {
		t.Errorf("llm policy on an slm-only agent uses slm: %+v %v", d, err)
	}
	if _, err = Route(cfg, config.Agent{Name: "empty"}, ""); err == nil || !strings.Contains(err.Error(), "no models") {
		t.Errorf("no models: %v", err)
	}
	if _, err = Route(cfg, config.Agent{Name: "odd", Role: "plan", Models: map[string]config.ModelRef{"xl": llm}}, "slm"); err == nil || !strings.Contains(err.Error(), "no model for tier slm") {
		t.Errorf("only an unknown tier: %v", err)
	}
}
