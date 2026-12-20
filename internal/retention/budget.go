// Package retention bounds process-wide in-memory state retained by protocol
// adapters. It accounts for logical payload bytes plus conservative per-object
// overhead so many tiny objects cannot bypass the byte ceiling.
package retention

import (
	"errors"
	"fmt"
	"reflect"
	"sync"
)

const (
	// DefaultMaxBytes leaves headroom under the Helm chart's 256 MiB limit for
	// request decoding, the engine, logs, and Go runtime overhead.
	DefaultMaxBytes             int64 = 96 << 20
	DefaultMaxFiles             int64 = 1_024
	DefaultMaxConversations     int64 = 1_024
	DefaultMaxConversationItems int64 = 16_384
	DefaultMaxCollections       int64 = 128
	DefaultMaxVectorPoints      int64 = 400_000
	DefaultTenantMaxBytes       int64 = 48 << 20
	DefaultAnonymousMaxBytes    int64 = 32 << 20
)

// ErrBudgetExceeded reports that retaining a mutation would cross a process
// limit. Callers must reject the mutation without partially applying it.
var ErrBudgetExceeded = errors.New("process retention budget exceeded")

// Usage is the retained state charged to a Budget. Bytes includes payload
// bytes and conservative object overhead; the counters close low-byte,
// high-object-count exhaustion paths independently.
type Usage struct {
	Bytes             int64
	Files             int64
	Conversations     int64
	ConversationItems int64
	Collections       int64
	VectorPoints      int64
}

// Add returns the field-wise sum of two usage values.
func (u Usage) Add(other Usage) Usage {
	return Usage{
		Bytes:             u.Bytes + other.Bytes,
		Files:             u.Files + other.Files,
		Conversations:     u.Conversations + other.Conversations,
		ConversationItems: u.ConversationItems + other.ConversationItems,
		Collections:       u.Collections + other.Collections,
		VectorPoints:      u.VectorPoints + other.VectorPoints,
	}
}

// Sub returns the field-wise difference of two usage values.
func (u Usage) Sub(other Usage) Usage {
	return Usage{
		Bytes:             u.Bytes - other.Bytes,
		Files:             u.Files - other.Files,
		Conversations:     u.Conversations - other.Conversations,
		ConversationItems: u.ConversationItems - other.ConversationItems,
		Collections:       u.Collections - other.Collections,
		VectorPoints:      u.VectorPoints - other.VectorPoints,
	}
}

// Limits contains process-wide ceilings plus per-tenant and anonymous
// allowances. The empty scope is always the single anonymous namespace.
type Limits struct {
	Usage
	PerTenant Usage
	Anonymous Usage
}

// DefaultLimits returns limits sized below the default deployment memory cap.
func DefaultLimits() Limits {
	return Limits{
		Usage: Usage{
			Bytes:             DefaultMaxBytes,
			Files:             DefaultMaxFiles,
			Conversations:     DefaultMaxConversations,
			ConversationItems: DefaultMaxConversationItems,
			Collections:       DefaultMaxCollections,
			VectorPoints:      DefaultMaxVectorPoints,
		},
		PerTenant: Usage{
			Bytes:             DefaultTenantMaxBytes,
			Files:             256,
			Conversations:     256,
			ConversationItems: 8_192,
			Collections:       64,
			VectorPoints:      100_000,
		},
		Anonymous: Usage{
			Bytes:             DefaultAnonymousMaxBytes,
			Files:             256,
			Conversations:     256,
			ConversationItems: 4_096,
			Collections:       32,
			VectorPoints:      100_000,
		},
	}
}

// Budget atomically tracks retained state shared by all in-process adapters.
type Budget struct {
	mu       sync.Mutex
	limits   Limits
	used     Usage
	scoped   map[string]Usage
	inFlight int64
}

// NewBudget creates an empty budget with the supplied limits.
func NewBudget(limits Limits) *Budget {
	return &Budget{limits: limits, scoped: make(map[string]Usage)}
}

// Adjust atomically applies delta only when every resulting field remains
// non-negative and at or below both its scope and process limits.
func (b *Budget) Adjust(scope string, delta Usage) error {
	return b.AdjustMany(map[string]Usage{scope: delta})
}

// AdjustMany atomically applies one mutation that moves usage across scopes,
// such as a process-wide FIFO evicting another tenant's oldest object.
func (b *Budget) AdjustMany(deltas map[string]Usage) error {
	if b == nil {
		return errors.New("retention budget is nil")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	next := b.used
	nextScoped := make(map[string]Usage, len(deltas))
	for scope, delta := range deltas {
		next = next.Add(delta)
		nextScoped[scope] = b.scoped[scope].Add(delta)
	}
	if usageNegative(next) {
		return errors.New("retention usage cannot be negative")
	}
	if err := b.checkProcessLimitsLocked(next, b.inFlight); err != nil {
		return err
	}
	for scope, usage := range nextScoped {
		if usageNegative(usage) {
			return errors.New("retention usage cannot be negative")
		}
		scopeLimits := b.limits.PerTenant
		scopeName := "tenant"
		if scope == "" {
			scopeLimits = b.limits.Anonymous
			scopeName = "anonymous"
		}
		if err := checkLimits(usage, scopeLimits, scopeName); err != nil {
			return err
		}
	}
	b.used = next
	for scope, usage := range nextScoped {
		b.scoped[scope] = usage
	}
	return nil
}

func (b *Budget) checkProcessLimitsLocked(retained Usage, inFlight int64) error {
	if err := checkLimits(retained, b.limits.Usage, "process"); err != nil {
		return err
	}
	if retained.Bytes+inFlight > b.limits.Bytes {
		return fmt.Errorf("%w: process retained and in-flight bytes limit is %d", ErrBudgetExceeded, b.limits.Bytes)
	}
	return nil
}

// Reservation charges aggregate request-processing memory before a body is
// decoded. Release is idempotent, and CommitMany atomically adds retained state
// after every owning store is locked without dropping still-live transient
// memory before the request handler returns.
type Reservation struct {
	mu        sync.Mutex
	budget    *Budget
	scope     string
	bytes     int64
	active    bool
	committed bool
}

// Reserve charges bytes against the process ceiling before allocation. Scope
// is retained so a successful transaction can commit to the authoritative
// tenant without accepting a client-selected identity.
func (b *Budget) Reserve(scope string, bytes int64) (*Reservation, error) {
	if b == nil {
		return nil, errors.New("retention budget is nil")
	}
	if bytes < 0 {
		return nil, errors.New("in-flight reservation cannot be negative")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkProcessLimitsLocked(b.used, b.inFlight+bytes); err != nil {
		return nil, err
	}
	b.inFlight += bytes
	return &Reservation{budget: b, scope: scope, bytes: bytes, active: true}, nil
}

// Grow extends an active reservation before a later processing phase allocates
// input indexes or generated output. A rejected growth leaves it unchanged.
func (r *Reservation) Grow(bytes int64) error {
	if r == nil {
		return errors.New("retention reservation is nil")
	}
	if bytes < 0 {
		return errors.New("reservation growth cannot be negative")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.active {
		return errors.New("retention reservation is no longer active")
	}
	if r.committed {
		return errors.New("retention reservation is already committed")
	}
	b := r.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.checkProcessLimitsLocked(b.used, b.inFlight+bytes); err != nil {
		return err
	}
	b.inFlight += bytes
	r.bytes += bytes
	return nil
}

// CommitMany atomically applies retained usage deltas while preserving the
// temporary charge until Release runs after response or stream serialization.
// A failed commit leaves the reservation reusable and does not alter retained
// accounting.
func (r *Reservation) CommitMany(deltas map[string]Usage) error {
	if r == nil {
		return errors.New("retention reservation is nil")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.active {
		return errors.New("retention reservation is no longer active")
	}
	if r.committed {
		return errors.New("retention reservation is already committed")
	}
	b := r.budget
	b.mu.Lock()
	defer b.mu.Unlock()
	next := b.used
	nextScoped := make(map[string]Usage, len(deltas))
	for scope, delta := range deltas {
		next = next.Add(delta)
		nextScoped[scope] = b.scoped[scope].Add(delta)
	}
	if usageNegative(next) {
		return errors.New("retention usage cannot be negative")
	}
	if err := b.checkProcessLimitsLocked(next, b.inFlight); err != nil {
		return err
	}
	for scope, usage := range nextScoped {
		if usageNegative(usage) {
			return errors.New("retention usage cannot be negative")
		}
		scopeLimits := b.limits.PerTenant
		scopeName := "tenant"
		if scope == "" {
			scopeLimits = b.limits.Anonymous
			scopeName = "anonymous"
		}
		if err := checkLimits(usage, scopeLimits, scopeName); err != nil {
			return err
		}
	}
	b.used = next
	for scope, usage := range nextScoped {
		b.scoped[scope] = usage
	}
	r.committed = true
	return nil
}

// Commit adds one scope's retained-state delta while keeping the request's
// transient reservation active through handler return.
func (r *Reservation) Commit(delta Usage) error {
	if r == nil {
		return errors.New("retention reservation is nil")
	}
	return r.CommitMany(map[string]Usage{r.scope: delta})
}

// Release returns a request's transient reservation to the process budget. It
// is safe to defer immediately after Reserve and call after commit, errors, or
// cancellation.
func (r *Reservation) Release() {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.active {
		return
	}
	b := r.budget
	b.mu.Lock()
	b.inFlight -= r.bytes
	if b.inFlight < 0 {
		b.inFlight = 0
	}
	b.mu.Unlock()
	r.active = false
	r.bytes = 0
}

// InFlightSnapshot returns currently reserved processing bytes for defensive
// tests and diagnostics.
func (b *Budget) InFlightSnapshot() int64 {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.inFlight
}

func usageNegative(usage Usage) bool {
	return usage.Bytes < 0 || usage.Files < 0 || usage.Conversations < 0 ||
		usage.ConversationItems < 0 || usage.Collections < 0 || usage.VectorPoints < 0
}

func checkLimits(used, limits Usage, prefix string) error {
	checks := []struct {
		name        string
		used, limit int64
	}{
		{"retained bytes", used.Bytes, limits.Bytes},
		{"files", used.Files, limits.Files},
		{"conversations", used.Conversations, limits.Conversations},
		{"conversation items", used.ConversationItems, limits.ConversationItems},
		{"vector collections", used.Collections, limits.Collections},
		{"vector points", used.VectorPoints, limits.VectorPoints},
	}
	for _, check := range checks {
		if check.used > check.limit {
			return fmt.Errorf("%w: %s %s limit is %d", ErrBudgetExceeded, prefix, check.name, check.limit)
		}
	}
	return nil
}

// Release removes retained usage. It is idempotent with respect to accounting
// drift so cleanup paths cannot turn a capacity error into a process panic.
func (b *Budget) Release(scope string, usage Usage) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	scoped := b.scoped[scope]
	released := Usage{
		Bytes:             min(scoped.Bytes, usage.Bytes),
		Files:             min(scoped.Files, usage.Files),
		Conversations:     min(scoped.Conversations, usage.Conversations),
		ConversationItems: min(scoped.ConversationItems, usage.ConversationItems),
		Collections:       min(scoped.Collections, usage.Collections),
		VectorPoints:      min(scoped.VectorPoints, usage.VectorPoints),
	}
	b.used = b.used.Sub(released)
	b.scoped[scope] = scoped.Sub(released)
}

// Adopt records trusted state that existed before a shared budget was attached.
// It may begin over limit, but every subsequent positive mutation is rejected
// until deletion brings usage back under the configured ceilings.
func (b *Budget) Adopt(scope string, usage Usage) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.used = b.used.Add(usage)
	b.scoped[scope] = b.scoped[scope].Add(usage)
	b.mu.Unlock()
}

// Snapshot returns the current usage for tests and diagnostics.
func (b *Budget) Snapshot() Usage {
	if b == nil {
		return Usage{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

// ScopedSnapshot returns usage retained by one authoritative tenant scope.
func (b *Budget) ScopedSnapshot(scope string) Usage {
	if b == nil {
		return Usage{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.scoped[scope]
}

// EstimateValue returns a conservative size for JSON-like retained values,
// including container overhead. Cycles are counted once rather than recursed.
func EstimateValue(value any) int64 {
	return estimateValue(reflect.ValueOf(value), make(map[visit]struct{}))
}

type visit struct {
	typ reflect.Type
	ptr uintptr
}

func estimateValue(v reflect.Value, seen map[visit]struct{}) int64 {
	if !v.IsValid() {
		return 0
	}
	if v.Kind() == reflect.Interface {
		if v.IsNil() {
			return 16
		}
		return 16 + estimateValue(v.Elem(), seen)
	}
	switch v.Kind() {
	case reflect.String:
		return 16 + int64(v.Len())
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		return int64(v.Type().Size())
	case reflect.Pointer:
		if v.IsNil() {
			return 8
		}
		key := visit{v.Type(), v.Pointer()}
		if _, ok := seen[key]; ok {
			return 8
		}
		seen[key] = struct{}{}
		return 8 + estimateValue(v.Elem(), seen)
	case reflect.Map:
		if v.IsNil() {
			return 8
		}
		key := visit{v.Type(), v.Pointer()}
		if _, ok := seen[key]; ok {
			return 8
		}
		seen[key] = struct{}{}
		size := int64(64 + 16*v.Len())
		iter := v.MapRange()
		for iter.Next() {
			size += estimateValue(iter.Key(), seen) + estimateValue(iter.Value(), seen)
		}
		return size
	case reflect.Slice:
		if v.IsNil() {
			return 24
		}
		key := visit{v.Type(), v.Pointer()}
		if _, ok := seen[key]; ok {
			return 24
		}
		seen[key] = struct{}{}
		size := int64(24)
		for i := 0; i < v.Len(); i++ {
			size += estimateValue(v.Index(i), seen)
		}
		return size
	case reflect.Array:
		size := int64(0)
		for i := 0; i < v.Len(); i++ {
			size += estimateValue(v.Index(i), seen)
		}
		return size
	case reflect.Struct:
		size := int64(0)
		for i := 0; i < v.NumField(); i++ {
			size += estimateValue(v.Field(i), seen)
		}
		return size
	default:
		return int64(v.Type().Size())
	}
}
