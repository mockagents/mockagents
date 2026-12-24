package trace

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSpansNestCloseAndNotify(t *testing.T) {
	changes := 0
	tr := New(func() { changes++ })
	ctx := WithTrace(context.Background(), tr)
	if FromContext(ctx) != tr || FromContext(context.Background()) != nil {
		t.Fatal("FromContext must return the attached trace, or nil")
	}
	attrs := map[string]any{"k": 1}
	pctx, parent := Start(ctx, "parent", KindStep, attrs)
	attrs["k"] = 2 // the span owns a copy
	_, child := Start(pctx, "child", KindTool, nil)
	child.Set("x", "y") // Set on a span started without attrs
	child.Event("ev", map[string]any{"n": 1})
	child.End(errors.New("boom"))
	child.End(nil) // a second End is ignored
	if changes != 5 {
		t.Errorf("onChange called %d times, want 5 (2 starts, set, event, first end)", changes)
	}

	spans := tr.Snapshot()
	if len(spans) != 2 {
		t.Fatalf("spans %+v", spans)
	}
	p, c := spans[0], spans[1]
	if p.ID != parent.ID() || c.ParentID != p.ID || p.ParentID != "" {
		t.Errorf("parentage: parent %+v child %+v", p, c)
	}
	if p.Attrs["k"] != 1 || p.Status != StatusRunning || p.End != nil {
		t.Errorf("parent %+v", p)
	}
	if c.Status != StatusError || c.Error != "boom" || c.Attrs["x"] != "y" || len(c.Events) != 1 || c.Events[0].Name != "ev" {
		t.Errorf("child %+v", c)
	}
	c.Attrs["x"] = "mutated"
	*c.End = time.Time{}
	if again := tr.Snapshot()[1]; again.Attrs["x"] != "y" || again.End.IsZero() {
		t.Error("Snapshot must be a deep copy")
	}
}

func TestCloseOpenOnlyTouchesRunningSpans(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{{errors.New("cancelled"), "cancelled"}, {nil, "closed when the run ended"}} {
		tr := New(nil)
		ctx := WithTrace(context.Background(), tr)
		_, done := Start(ctx, "done", KindStep, nil)
		done.End(nil)
		Start(ctx, "open", KindStep, nil)
		tr.CloseOpen(tc.err)
		s := tr.Snapshot()
		if s[0].Status != StatusOK || s[0].Error != "" {
			t.Errorf("finished span changed: %+v", s[0])
		}
		if s[1].Status != StatusError || s[1].Error != tc.want || s[1].End == nil {
			t.Errorf("open span %+v, want error %q", s[1], tc.want)
		}
	}
}

func TestNilTraceAndHandleAreNoOps(t *testing.T) {
	ctx, h := Start(context.Background(), "x", KindStep, nil)
	if h != nil || ctx != context.Background() {
		t.Fatal("without a trace, Start returns ctx unchanged and a nil handle")
	}
	h.Set("a", 1)
	h.Event("e", nil)
	h.End(nil)
	if h.ID() != "" {
		t.Error("nil handle has no id")
	}
	var tr *Trace
	tr.CloseOpen(nil)
	if tr.Snapshot() != nil {
		t.Error("nil trace has no spans")
	}
}

func TestRestoreContinuesIDs(t *testing.T) {
	tr := New(nil)
	Start(WithTrace(context.Background(), tr), "old", KindStep, nil)
	r := Restore(tr.Snapshot())
	n := 0
	r.SetOnChange(func() { n++ })
	_, h := Start(WithTrace(context.Background(), r), "new", KindStep, nil)
	s := r.Snapshot()
	if len(s) != 2 || s[0].Name != "old" || s[0].ID == h.ID() {
		t.Errorf("restored spans must keep unique ids: %+v", s)
	}
	if n != 1 {
		t.Errorf("SetOnChange callback ran %d times, want 1", n)
	}
}

func TestDurationMS(t *testing.T) {
	start := time.Now().Add(-time.Minute)
	end := start.Add(1500 * time.Millisecond)
	if d := (Span{Start: start, End: &end}).DurationMS(); d != 1500 {
		t.Errorf("closed span = %d ms", d)
	}
	if d := (Span{Start: start}).DurationMS(); d < 60_000 {
		t.Errorf("open span measures until now, got %d ms", d)
	}
}
