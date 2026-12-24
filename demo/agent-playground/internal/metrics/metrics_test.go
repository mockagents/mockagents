package metrics

import (
	"strings"
	"testing"
)

func TestWriteRendersPrometheusText(t *testing.T) {
	r := New()
	r.Inc("playground_retries_total", "reason", "transport")
	r.Add("playground_retries_total", 2, "reason", "rate_limited")
	r.Inc("playground_retries_total", "reason", "transport")
	r.Set("playground_runs_in_progress", 5)
	r.Set("playground_runs_in_progress", 3) // a gauge replaces, a counter adds
	r.Inc("custom_total", "a", "q\"b\\s\nn", "z", "1")

	var b strings.Builder
	r.Write(&b)
	want := `# TYPE custom_total counter
custom_total{a="q\"b\\s\nn",z="1"} 1
# HELP playground_retries_total Retries performed, by reason.
# TYPE playground_retries_total counter
playground_retries_total{reason="rate_limited"} 2
playground_retries_total{reason="transport"} 2
# HELP playground_runs_in_progress Runs currently in_progress.
# TYPE playground_runs_in_progress gauge
playground_runs_in_progress 3
`
	if b.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", b.String(), want)
	}
	if v := r.Value("playground_retries_total", "reason", "transport"); v != 2 {
		t.Errorf("Value = %v", v)
	}
	if v := r.Sum("playground_retries_total"); v != 4 {
		t.Errorf("Sum = %v", v)
	}
}

func TestNilRegistryDiscardsWrites(t *testing.T) {
	var r *Registry
	r.Inc("x")
	r.Set("x", 1)
}
