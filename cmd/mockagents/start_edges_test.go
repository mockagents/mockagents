package main

import (
	"testing"

	"github.com/mockagents/mockagents/internal/config"
	"github.com/mockagents/mockagents/internal/types"
	"github.com/mockagents/mockagents/internal/vector"
)

// One bad fixture must not take the good ones down, nor leave a half-seeded
// collection behind.
func TestRegisterVectorCollections_SkipsBadFixtures(t *testing.T) {
	fixture := func(name string, spec types.VectorCollectionSpec) *config.VectorCollectionLoadResult {
		return &config.VectorCollectionLoadResult{FilePath: name + ".yaml", Definition: &types.VectorCollectionDefinition{
			APIVersion: types.AgentAPIVersion, Kind: types.VectorCollectionKind, Metadata: types.Metadata{Name: name}, Spec: spec,
		}}
	}
	good := types.VectorCollectionSpec{Dimension: 2, Metric: "cosine", Points: []types.VectorPoint{{ID: "a", Vector: []float64{1, 0}}}}
	wrongDim, badMetric := good, good
	wrongDim.Points = []types.VectorPoint{{ID: "a", Vector: []float64{1}}}
	badMetric.Metric = "manhattan"

	store, loaded := registerVectorCollections([]*config.VectorCollectionLoadResult{
		nil, {}, fixture("wrong-dim", wrongDim), fixture("bad-metric", badMetric), fixture("docs", good), fixture("docs", good),
	}, quietLogger())
	if loaded != 1 {
		t.Errorf("loaded %d, want only the first docs collection", loaded)
	}
	for _, name := range []string{"wrong-dim", "bad-metric"} {
		if _, err := store.Collection(name); err == nil {
			t.Errorf("%s was registered", name)
		}
	}
	if r, err := store.QueryWithInfo("docs", vector.Query{Vector: []float64{1, 0}, TopK: 5}); err != nil || len(r.Matches) != 1 {
		t.Errorf("docs: %+v, %v", r, err)
	}
}

func TestQuotaDefaultsRejectTypos(t *testing.T) {
	for _, name := range []string{"MOCKAGENTS_DEFAULT_RATE_PER_SEC", "MOCKAGENTS_DEFAULT_RATE_BURST", "MOCKAGENTS_DEFAULT_MONTHLY_SPEND_USD"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "ten")
			if cfg, err := quotaDefaultsFromEnv(); err == nil {
				t.Errorf("accepted, enforcement silently became %+v", cfg)
			}
			t.Setenv(name, "3")
			if _, err := quotaDefaultsFromEnv(); err != nil {
				t.Error(err)
			}
		})
	}
}
