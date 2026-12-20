// Package vector implements the provider-neutral deterministic core for
// VectorMock. It performs no network IO and keeps all state in bounded memory.
package vector

import (
	"container/heap"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strings"
	"sync"

	commonchaos "github.com/mockagents/mockagents/internal/chaos"
	"github.com/mockagents/mockagents/internal/retention"
)

const (
	MaxDimensions = 65536
	MaxTopK       = 1000
	MaxPoints     = 100000
	// MaxResultBytes bounds cloned result state before adapters encode it.
	// Route reservations also cover worst-case JSON string escaping.
	MaxResultBytes int64 = 8 << 20
)

type Metric string

const (
	Cosine    Metric = "cosine"
	Dot       Metric = "dot"
	Euclidean Metric = "euclidean"
)

var (
	ErrCollectionNotFound = errors.New("vector collection not found")
	ErrCollectionExists   = errors.New("vector collection already exists")
	ErrDimensionMismatch  = errors.New("vector dimension mismatch")
	ErrInvalidMetric      = errors.New("invalid vector metric")
	ErrInvalidTopK        = errors.New("invalid top-k")
	ErrPointNotFound      = errors.New("vector point not found")
	ErrCollectionFull     = errors.New("vector collection point limit exceeded")
	ErrRetentionLimit     = retention.ErrBudgetExceeded
	ErrResultTooLarge     = fmt.Errorf("%w: vector result exceeds %d bytes", retention.ErrBudgetExceeded, MaxResultBytes)
)

type CollectionConfig struct {
	Name       string `json:"name"`
	Dimension  int    `json:"dimension"`
	Metric     Metric `json:"metric"`
	PointCount int    `json:"point_count"`
}

type Point struct {
	ID         string         `json:"id"`
	ExternalID any            `json:"-"`
	Vector     []float64      `json:"vector"`
	Metadata   map[string]any `json:"metadata,omitempty"`
}

type Match struct {
	ID         string         `json:"id"`
	ExternalID any            `json:"-"`
	Score      float64        `json:"score"`
	Metadata   map[string]any `json:"metadata,omitempty"`
	// Vector is an aligned snapshot of the matched point. Adapters that expose
	// embeddings can project it without a second, racy store lookup.
	Vector []float64 `json:"-"`
}

type Query struct {
	Vector   []float64
	TopK     int
	Filter   map[string]any
	MinScore *float64
	// RequestKey and ForcedChaos provide request-scoped deterministic chaos
	// context without coupling the provider-neutral store to HTTP.
	RequestKey  string
	ForcedChaos string
	Operation   string
}

type QueryResult struct {
	Matches     []Match
	Partial     bool
	ChaosAction string
	ChaosSource string
}

type queryCandidate struct {
	match  Match
	meta   map[string]any
	vector []float64
}

// queryCandidateHeap keeps the worst retained candidate at index zero so a
// scan never allocates in proportion to the collection's full point count.
type queryCandidateHeap []queryCandidate

func (h queryCandidateHeap) Len() int { return len(h) }
func (h queryCandidateHeap) Less(i, j int) bool {
	if h[i].match.Score != h[j].match.Score {
		return h[i].match.Score < h[j].match.Score
	}
	return h[i].match.ID > h[j].match.ID
}
func (h queryCandidateHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *queryCandidateHeap) Push(value any) {
	*h = append(*h, value.(queryCandidate))
}
func (h *queryCandidateHeap) Pop() any {
	old := *h
	value := old[len(old)-1]
	*h = old[:len(old)-1]
	return value
}

func candidateBetter(left, right queryCandidate) bool {
	if left.match.Score != right.match.Score {
		return left.match.Score > right.match.Score
	}
	return left.match.ID < right.match.ID
}

type collection struct {
	dimension          int
	metric             Metric
	points             map[string]Point
	retentionScope     string
	partialResultLimit *int
	chaosSeed          int64
	chaosRate          *float64
	operationRates     map[string]float64
}

// SetPartialResultLimit configures deterministic post-ranking truncation for a
// collection. A nil limit disables the fault; zero returns an empty partial page.
func (s *Store) SetPartialResultLimit(name string, limit *int) error {
	return s.SetPartialResultPolicy(name, limit, 0, nil)
}

// SetPartialResultPolicy configures truncation plus an optional deterministic
// rate. A nil rate preserves the legacy always-on partial-result fixture.
func (s *Store) SetPartialResultPolicy(name string, limit *int, seed int64, rate *float64) error {
	return s.SetPartialResultScopedPolicy(name, limit, seed, rate, nil)
}

// SetPartialResultScopedPolicy adds exact provider-operation rate overrides.
func (s *Store) SetPartialResultScopedPolicy(name string, limit *int, seed int64, rate *float64, operationRates map[string]float64) error {
	if limit != nil && (*limit < 0 || *limit > MaxTopK) {
		return fmt.Errorf("partial result limit must be between 0 and %d", MaxTopK)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.collections[name]
	if c == nil {
		return fmt.Errorf("%w: %q", ErrCollectionNotFound, name)
	}
	if limit == nil {
		c.partialResultLimit = nil
	} else {
		value := *limit
		c.partialResultLimit = &value
	}
	c.chaosSeed = seed
	if rate == nil {
		c.chaosRate = nil
	} else {
		value := *rate
		c.chaosRate = &value
	}
	c.operationRates = make(map[string]float64, len(operationRates))
	for operation, value := range operationRates {
		c.operationRates[operation] = value
	}
	return nil
}

// Store is a concurrency-safe in-memory vector store. The zero value is usable.
type Store struct {
	mu          sync.RWMutex
	collections map[string]*collection
	globalSeed  int64
	globalRate  *float64
	budget      *retention.Budget
}

const (
	collectionRetentionOverhead int64 = 512
	pointRetentionOverhead      int64 = 256
)

// SetRetentionBudget attaches the process-wide adapter budget. Existing
// declarative fixtures are adopted so future HTTP mutations cannot increase an
// already-over-limit startup store until deletions bring it back under budget.
func (s *Store) SetRetentionBudget(budget *retention.Budget) {
	if budget == nil {
		budget = retention.NewBudget(retention.DefaultLimits())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.budget == budget {
		return
	}
	usages := s.retentionUsagesLocked()
	if s.budget != nil {
		for scope, usage := range usages {
			s.budget.Release(scope, usage)
		}
	}
	for scope, usage := range usages {
		budget.Adopt(scope, usage)
	}
	s.budget = budget
}

func (s *Store) budgetLocked() *retention.Budget {
	if s.budget == nil {
		s.budget = retention.NewBudget(retention.DefaultLimits())
	}
	return s.budget
}

// RetentionBudget returns the store's shared process budget, initializing the
// zero value for adapters that are constructed outside DefaultRegistry.
func (s *Store) RetentionBudget() *retention.Budget {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.budgetLocked()
}

func (s *Store) retentionUsagesLocked() map[string]retention.Usage {
	usages := make(map[string]retention.Usage)
	for name, c := range s.collections {
		usages[c.retentionScope] = usages[c.retentionScope].Add(collectionRetentionUsage(name, c))
	}
	return usages
}

func collectionRetentionUsage(name string, c *collection) retention.Usage {
	usage := retention.Usage{
		Bytes:       collectionRetentionOverhead + int64(len(name)),
		Collections: 1,
	}
	for _, point := range c.points {
		usage = usage.Add(pointRetentionUsage(point))
	}
	return usage
}

func pointRetentionUsage(point Point) retention.Usage {
	return retention.Usage{
		Bytes: pointRetentionOverhead + int64(len(point.ID)) + int64(len(point.Vector))*8 +
			retention.EstimateValue(point.ExternalID) + retention.EstimateValue(point.Metadata),
		VectorPoints: 1,
	}
}

// ResultBytes estimates cloned match memory so adapters that combine multiple
// store queries can enforce the same aggregate result ceiling.
func ResultBytes(matches []Match) int64 {
	var bytes int64
	for _, match := range matches {
		bytes += pointRetentionUsage(Point{
			ID: match.ID, ExternalID: match.ExternalID, Vector: match.Vector, Metadata: match.Metadata,
		}).Bytes
	}
	return bytes
}

// SetGlobalChaosPolicy supplies the lowest-precedence deterministic rate used
// by collections that do not declare a service rate.
func (s *Store) SetGlobalChaosPolicy(seed int64, rate *float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.globalSeed = seed
	if rate == nil {
		s.globalRate = nil
		return
	}
	value := *rate
	s.globalRate = &value
}

// ScopedCollectionName returns the internal collection key used for tenant
// isolation. Anonymous single-tenant collections retain their public name.
func ScopedCollectionName(tenantID, name string) string {
	if tenantID == "" {
		return name
	}
	return tenantID + "\x00" + name
}

func (s *Store) CreateCollection(name string, dimension int, metric Metric) error {
	return s.CreateCollectionForScope("", name, dimension, metric)
}

// CreateCollectionForScope creates a collection charged to the authoritative
// tenant scope supplied by the caller. Collection names never select budgets.
func (s *Store) CreateCollectionForScope(scope, name string, dimension int, metric Metric) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("collection name is required")
	}
	if dimension <= 0 || dimension > MaxDimensions {
		return fmt.Errorf("dimension must be between 1 and %d", MaxDimensions)
	}
	metric = Metric(strings.ToLower(string(metric)))
	if metric != Cosine && metric != Dot && metric != Euclidean {
		return fmt.Errorf("%w: %q", ErrInvalidMetric, metric)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.collections == nil {
		s.collections = make(map[string]*collection)
	}
	if _, exists := s.collections[name]; exists {
		return fmt.Errorf("%w: %q", ErrCollectionExists, name)
	}
	if err := s.budgetLocked().Adjust(scope, retention.Usage{
		Bytes:       collectionRetentionOverhead + int64(len(name)),
		Collections: 1,
	}); err != nil {
		return err
	}
	s.collections[name] = &collection{
		dimension: dimension, metric: metric, points: make(map[string]Point), retentionScope: scope,
	}
	return nil
}

// CreatePendingCollection reserves a collection whose dimension is learned
// atomically from its first upsert, matching Chroma's create-before-embed flow.
func (s *Store) CreatePendingCollection(name string, metric Metric) error {
	return s.CreatePendingCollectionForScope("", name, metric)
}

// CreatePendingCollectionForScope reserves a pending collection against the
// caller's authoritative tenant scope.
func (s *Store) CreatePendingCollectionForScope(scope, name string, metric Metric) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("collection name is required")
	}
	metric = Metric(strings.ToLower(string(metric)))
	if metric != Cosine && metric != Dot && metric != Euclidean {
		return fmt.Errorf("%w: %q", ErrInvalidMetric, metric)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.collections == nil {
		s.collections = make(map[string]*collection)
	}
	if _, ok := s.collections[name]; ok {
		return fmt.Errorf("%w: %q", ErrCollectionExists, name)
	}
	if err := s.budgetLocked().Adjust(scope, retention.Usage{
		Bytes:       collectionRetentionOverhead + int64(len(name)),
		Collections: 1,
	}); err != nil {
		return err
	}
	s.collections[name] = &collection{metric: metric, points: make(map[string]Point), retentionScope: scope}
	return nil
}

func (s *Store) Collection(name string) (CollectionConfig, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.collections[name]
	if c == nil {
		return CollectionConfig{}, fmt.Errorf("%w: %q", ErrCollectionNotFound, name)
	}
	return CollectionConfig{Name: name, Dimension: c.dimension, Metric: c.metric, PointCount: len(c.points)}, nil
}

// CollectionsWithPrefix snapshots collection metadata for adapter-level
// namespace summaries without exposing mutable internal state.
func (s *Store) CollectionsWithPrefix(prefix string) []CollectionConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]CollectionConfig, 0)
	for name, c := range s.collections {
		if name == prefix || strings.HasPrefix(name, prefix+"\x01") {
			out = append(out, CollectionConfig{Name: name, Dimension: c.dimension, Metric: c.metric, PointCount: len(c.points)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Store) Collections() []CollectionConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]CollectionConfig, 0, len(s.collections))
	for name, c := range s.collections {
		out = append(out, CollectionConfig{Name: name, Dimension: c.dimension, Metric: c.metric, PointCount: len(c.points)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Store) DeleteCollection(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.collections[name]
	if !ok {
		return fmt.Errorf("%w: %q", ErrCollectionNotFound, name)
	}
	delete(s.collections, name)
	s.budgetLocked().Release(c.retentionScope, collectionRetentionUsage(name, c))
	return nil
}

func (s *Store) Upsert(name string, points []Point) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.collections[name]
	if c == nil {
		return fmt.Errorf("%w: %q", ErrCollectionNotFound, name)
	}
	// Validate the entire batch before mutating so a bad final point cannot
	// leave a partially-applied upsert.
	targetDimension := c.dimension
	if targetDimension == 0 && len(points) > 0 {
		targetDimension = len(points[0].Vector)
		// A pending collection learns its dimension from the first vector,
		// under the same bounds CreateCollection enforces. An empty vector
		// would leave the dimension at 0, so the next upsert could learn a
		// different one and Query would index past the short points.
		if targetDimension == 0 || targetDimension > MaxDimensions {
			return fmt.Errorf("point %q: %w: dimension must be between 1 and %d",
				points[0].ID, ErrDimensionMismatch, MaxDimensions)
		}
	}
	for i, point := range points {
		if point.ID == "" {
			return fmt.Errorf("point %d: id is required", i)
		}
		if len(point.Vector) != targetDimension {
			return fmt.Errorf("point %q: %w: got %d, want %d", point.ID, ErrDimensionMismatch, len(point.Vector), targetDimension)
		}
		for _, value := range point.Vector {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				return fmt.Errorf("point %q: vector values must be finite", point.ID)
			}
		}
	}
	replacements := make(map[string]Point, len(points))
	for _, point := range points {
		replacements[point.ID] = point
	}
	newIDs := 0
	var delta retention.Usage
	for id, point := range replacements {
		newUsage := pointRetentionUsage(point)
		if old, exists := c.points[id]; exists {
			delta = delta.Add(newUsage.Sub(pointRetentionUsage(old)))
		} else {
			newIDs++
			delta = delta.Add(newUsage)
		}
	}
	if len(c.points)+newIDs > MaxPoints {
		return fmt.Errorf("%w: maximum %d", ErrCollectionFull, MaxPoints)
	}
	if err := s.budgetLocked().Adjust(c.retentionScope, delta); err != nil {
		return err
	}
	c.dimension = targetDimension
	for _, point := range replacements {
		c.points[point.ID] = clonePoint(point)
	}
	return nil
}

func (s *Store) Fetch(name string, ids []string) ([]Point, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.collections[name]
	if c == nil {
		return nil, fmt.Errorf("%w: %q", ErrCollectionNotFound, name)
	}
	out := make([]Point, 0, min(len(ids), int(MaxResultBytes/pointRetentionOverhead)))
	var resultBytes int64
	for _, id := range ids {
		if point, ok := c.points[id]; ok {
			resultBytes += pointRetentionUsage(point).Bytes
			if resultBytes > MaxResultBytes {
				return nil, ErrResultTooLarge
			}
			out = append(out, clonePoint(point))
		}
	}
	return out, nil
}

// HasAny reports whether a collection contains any requested id without
// cloning point payloads. Chroma uses it to validate add-only writes.
func (s *Store) HasAny(name string, ids []string) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.collections[name]
	if c == nil {
		return false, fmt.Errorf("%w: %q", ErrCollectionNotFound, name)
	}
	for _, id := range ids {
		if _, ok := c.points[id]; ok {
			return true, nil
		}
	}
	return false, nil
}

// List returns a stable-ID ordered page, optionally filtered by metadata.
func (s *Store) List(name string, filter map[string]any, limit, offset int) ([]Point, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.collections[name]
	if c == nil {
		return nil, fmt.Errorf("%w: %q", ErrCollectionNotFound, name)
	}
	ids := make([]string, 0, len(c.points))
	for id, p := range c.points {
		if metadataMatches(p.Metadata, filter) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	if offset < 0 {
		offset = 0
	}
	if offset >= len(ids) {
		return []Point{}, nil
	}
	ids = ids[offset:]
	if limit > 0 && len(ids) > limit {
		ids = ids[:limit]
	}
	var resultBytes int64
	for _, id := range ids {
		resultBytes += pointRetentionUsage(c.points[id]).Bytes
		if resultBytes > MaxResultBytes {
			return nil, ErrResultTooLarge
		}
	}
	out := make([]Point, len(ids))
	for i, id := range ids {
		out[i] = clonePoint(c.points[id])
	}
	return out, nil
}

func (s *Store) Delete(name string, ids []string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.collections[name]
	if c == nil {
		return 0, fmt.Errorf("%w: %q", ErrCollectionNotFound, name)
	}
	deleted := 0
	var released retention.Usage
	for _, id := range ids {
		if point, ok := c.points[id]; ok {
			released = released.Add(pointRetentionUsage(point))
			delete(c.points, id)
			deleted++
		}
	}
	s.budgetLocked().Release(c.retentionScope, released)
	return deleted, nil
}

func (s *Store) DeleteAll(name string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.collections[name]
	if c == nil {
		return 0, fmt.Errorf("%w: %q", ErrCollectionNotFound, name)
	}
	deleted := len(c.points)
	var released retention.Usage
	for _, point := range c.points {
		released = released.Add(pointRetentionUsage(point))
	}
	c.points = make(map[string]Point)
	s.budgetLocked().Release(c.retentionScope, released)
	return deleted, nil
}

func (s *Store) Query(name string, query Query) ([]Match, error) {
	result, err := s.QueryWithInfo(name, query)
	return result.Matches, err
}

// QueryWithInfo returns ranked matches plus whether a configured fault
// intentionally truncated the result set.
func (s *Store) QueryWithInfo(name string, query Query) (QueryResult, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.collections[name]
	if c == nil {
		return QueryResult{}, fmt.Errorf("%w: %q", ErrCollectionNotFound, name)
	}
	if len(query.Vector) != c.dimension {
		return QueryResult{}, fmt.Errorf("%w: got %d, want %d", ErrDimensionMismatch, len(query.Vector), c.dimension)
	}
	if query.TopK <= 0 || query.TopK > MaxTopK {
		return QueryResult{}, fmt.Errorf("%w: must be between 1 and %d", ErrInvalidTopK, MaxTopK)
	}
	for _, value := range query.Vector {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return QueryResult{}, errors.New("query vector values must be finite")
		}
	}
	// Candidates carry references while ranked, then only the bounded TopK
	// survivors are cloned. The heap prevents concurrent queries from each
	// allocating in proportion to a 100k-point collection.
	candidates := make(queryCandidateHeap, 0, min(query.TopK, len(c.points)))
	heap.Init(&candidates)
	for _, point := range c.points {
		if !metadataMatches(point.Metadata, query.Filter) {
			continue
		}
		score := similarity(c.metric, query.Vector, point.Vector)
		if math.IsNaN(score) || math.IsInf(score, 0) {
			return QueryResult{}, errors.New("vector score is not finite")
		}
		if query.MinScore != nil && score < *query.MinScore {
			continue
		}
		candidate := queryCandidate{
			match:  Match{ID: point.ID, ExternalID: point.ExternalID, Score: score},
			meta:   point.Metadata,
			vector: point.Vector,
		}
		if len(candidates) < query.TopK {
			heap.Push(&candidates, candidate)
		} else if candidateBetter(candidate, candidates[0]) {
			candidates[0] = candidate
			heap.Fix(&candidates, 0)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].match.Score != candidates[j].match.Score {
			return candidates[i].match.Score > candidates[j].match.Score
		}
		return candidates[i].match.ID < candidates[j].match.ID
	})
	matches := make([]Match, 0, len(candidates))
	var resultBytes int64
	for _, cand := range candidates {
		resultBytes += pointRetentionUsage(Point{
			ID: cand.match.ID, ExternalID: cand.match.ExternalID, Vector: cand.vector, Metadata: cand.meta,
		}).Bytes
		if resultBytes > MaxResultBytes {
			return QueryResult{}, ErrResultTooLarge
		}
		matches = append(matches, cand.match)
	}
	// Clone the surviving metadata before the slice escapes, while the read
	// lock is still held. Done after the partial-result fault below would be
	// lazier still, but that truncation is chaos-conditional and the clone
	// must not depend on whether a fault fired.
	for i := range matches {
		matches[i].Metadata = cloneMap(candidates[i].meta)
		matches[i].Vector = append([]float64(nil), candidates[i].vector...)
	}
	partial := false
	policy := commonchaos.InheritGlobal(commonchaos.Policy{Seed: c.chaosSeed, Rate: c.chaosRate}, s.globalSeed, s.globalRate)
	policy, operation := commonchaos.ForOperation(policy, query.Operation, c.operationRates)
	decision := commonchaos.Decide(policy, query.RequestKey+"\x00"+operation, "partial", query.ForcedChaos)
	if c.partialResultLimit != nil && len(matches) > *c.partialResultLimit && decision.Apply {
		matches = matches[:*c.partialResultLimit]
		partial = true
	}
	result := QueryResult{Matches: matches, Partial: partial}
	if partial {
		result.ChaosAction = "partial"
		result.ChaosSource = decision.Source
	}
	return result, nil
}

func similarity(metric Metric, a, b []float64) float64 {
	switch metric {
	case Dot:
		var dot float64
		for i := range a {
			dot += a[i] * b[i]
		}
		return dot
	case Euclidean:
		var distance float64
		for i := range a {
			distance = math.Hypot(distance, a[i]-b[i])
		}
		return 1 / (1 + distance)
	default:
		var maxA, maxB float64
		for i := range a {
			maxA = math.Max(maxA, math.Abs(a[i]))
			maxB = math.Max(maxB, math.Abs(b[i]))
		}
		if maxA == 0 || maxB == 0 {
			return 0
		}
		var dot, aa, bb float64
		for i := range a {
			sa, sb := a[i]/maxA, b[i]/maxB
			dot += sa * sb
			aa += sa * sa
			bb += sb * sb
		}
		return dot / (math.Sqrt(aa) * math.Sqrt(bb))
	}
}

func metadataMatches(metadata, filter map[string]any) bool {
	for key, want := range filter {
		got, ok := metadata[key]
		if !ok || !reflect.DeepEqual(got, want) {
			return false
		}
	}
	return true
}

func clonePoint(point Point) Point {
	return Point{ID: point.ID, ExternalID: point.ExternalID, Vector: append([]float64(nil), point.Vector...), Metadata: cloneMap(point.Metadata)}
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = cloneValue(value)
	}
	return out
}

func cloneValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return cloneMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i := range typed {
			out[i] = cloneValue(typed[i])
		}
		return out
	default:
		return value
	}
}
