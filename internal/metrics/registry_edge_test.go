package metrics

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestDefaultRegistryRecordsAndRestamps(t *testing.T) {
	Default().Reset()
	t.Cleanup(func() { Default().Reset(); SetVersion("dev") })
	SetVersion("9.8.7")
	SetVersion("") // an unset ldflag must not erase the known version
	RecordRequest("openai", "bot", 200, time.Millisecond)
	RecordScenarioMatch("bot", "hello", "contentContains")
	RecordChaos("bot", "latency")
	body := Default().Render()
	parse(t, body)
	for _, want := range []string{`version="9.8.7"`, `status="200"`, `scenario="hello"`, `latency`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(body, `version="dev"`) {
		t.Error("the placeholder version is still exported")
	}
}

func TestStatusLabelIsTheCode(t *testing.T) {
	for _, code := range []int{200, 201, 400, 401, 402, 403, 404, 408, 429, 500, 502, 503, 418, 529} {
		if got := statusLabel(code); got != fmt.Sprint(code) {
			t.Errorf("statusLabel(%d) = %q", code, got)
		}
	}
	if got := statusLabel(0); got == "200" || got == "0" || got == "" {
		t.Errorf("a connection with no status line is labelled %q", got)
	}
}

func TestGaugeHelpIsEscaped(t *testing.T) {
	r := New("dev")
	r.RegisterGauge("mockagents_odd", "back\\slash\nsecond line", nil, nil, func() float64 { return 3 })
	body := r.Render()
	parse(t, body)
	if !strings.Contains(body, `back\\slash\nsecond line`) {
		t.Errorf("HELP not escaped:\n%s", body)
	}
}

func TestLessValues(t *testing.T) {
	for _, tc := range []struct {
		a, b []string
		want bool
	}{
		{[]string{"a"}, []string{"b"}, true},
		{[]string{"b"}, []string{"a"}, false},
		{[]string{"a"}, []string{"a", "b"}, true},
		{[]string{"a", "b"}, []string{"a"}, false},
		{[]string{"a"}, []string{"a"}, false},
	} {
		if got := lessValues(tc.a, tc.b); got != tc.want {
			t.Errorf("lessValues(%v, %v) = %v", tc.a, tc.b, got)
		}
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("gone") }

func TestWriteToReportsWriterFailure(t *testing.T) {
	if _, err := New("dev").WriteTo(brokenWriter{}); err == nil {
		t.Error("write failure swallowed")
	}
}
