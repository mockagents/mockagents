package adapter

import (
	"context"
	"net/http"

	"github.com/mockagents/mockagents/internal/engine"
	"github.com/mockagents/mockagents/internal/retention"
)

const (
	fileRetentionOverhead           int64 = 256
	batchRetentionOverhead          int64 = 512
	conversationRetentionOverhead   int64 = 512
	conversationItemOverhead        int64 = 256
	responseRetentionOverhead       int64 = 256
	anthropicBatchRetentionOverhead int64 = 512
	responsesReplayExpansionFactor  int64 = 6
)

type requestReservationKey struct{}

// withInFlightBudget reserves aggregate process memory before a JSON route
// parses its body. The multiplier covers raw bytes, numeric slice expansion,
// maps, and decoder overhead; retained clones are charged separately.
func withInFlightBudget(
	budget *retention.Budget,
	maxBytes int64,
	writeError func(http.ResponseWriter, error),
	next http.HandlerFunc,
) http.HandlerFunc {
	return withInFlightBudgetFactor(budget, maxBytes, 0, 6, writeError, next)
}

func withInFlightBudgetFloor(
	budget *retention.Budget,
	maxBytes, minimumBytes int64,
	writeError func(http.ResponseWriter, error),
	next http.HandlerFunc,
) http.HandlerFunc {
	return withInFlightBudgetFactor(budget, maxBytes, minimumBytes, 6, writeError, next)
}

func withInFlightBudgetFactor(
	budget *retention.Budget,
	maxBytes, minimumBytes, factor int64,
	writeError func(http.ResponseWriter, error),
	next http.HandlerFunc,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		bytes := int64(0)
		if r.Body != nil && r.ContentLength != 0 {
			bytes = r.ContentLength
			if bytes < 0 || bytes > maxBytes {
				bytes = maxBytes
			}
			bytes *= factor
		}
		if bytes < minimumBytes {
			bytes = minimumBytes
		}
		reservation, err := budget.Reserve(engine.TenantIDFromContext(r.Context()), bytes)
		if err != nil {
			writeError(w, err)
			return
		}
		defer reservation.Release()
		ctx := context.WithValue(r.Context(), requestReservationKey{}, reservation)
		next(w, r.WithContext(ctx))
	}
}

func requestReservation(r *http.Request) *retention.Reservation {
	if r == nil {
		return nil
	}
	reservation, _ := r.Context().Value(requestReservationKey{}).(*retention.Reservation)
	return reservation
}

func selectRetentionBudget(budgets []*retention.Budget) *retention.Budget {
	if len(budgets) > 0 && budgets[0] != nil {
		return budgets[0]
	}
	return retention.NewBudget(retention.DefaultLimits())
}

func writeRetentionError(w http.ResponseWriter, err error) {
	writeError(w, http.StatusInsufficientStorage, "resource_limit_exceeded", err.Error())
}

func fileRetentionUsage(entry *fileEntry) retention.Usage {
	if entry == nil {
		return retention.Usage{}
	}
	return retention.Usage{
		Bytes: fileRetentionOverhead + int64(len(entry.ID)+len(entry.Filename)+len(entry.Purpose)+len(entry.data)),
		Files: 1,
	}
}

func batchRetentionUsage(state *batchState) retention.Usage {
	if state == nil {
		return retention.Usage{}
	}
	b := state.base
	return retention.Usage{Bytes: batchRetentionOverhead + int64(
		len(b.ID)+len(b.Object)+len(b.Endpoint)+len(b.InputFileID)+len(b.CompletionWindow)+
			len(state.outputFileID)+len(state.errorFileID),
	) + retention.EstimateValue(b.Metadata)}
}

func conversationItemRetentionUsage(item conversationItem) retention.Usage {
	return retention.Usage{
		Bytes: conversationItemOverhead + int64(len(item.ID)+len(item.Type)+len(item.Object)+len(item.Role)+
			len(item.Content)+len(item.Status)+len(item.CallID)+len(item.Name)+len(item.Arguments)+len(item.Output)),
		ConversationItems: 1,
	}
}

func responseRetentionUsage(key responseKey, response storedResponse) retention.Usage {
	return retention.Usage{
		Bytes: responseRetentionOverhead + int64(len(key.tenant)+len(key.id)) + retention.EstimateValue(response.msgs),
	}
}

// responseReplayBytes charges a replay snapshot before its message structs are
// copied into the current request. EstimateValue includes nested tool-call maps
// and slices rather than accounting for message count alone.
func responseReplayBytes(messages []engine.RequestMessage) int64 {
	return retention.EstimateValue(messages)
}

// conversationReplayBytes covers both the stored item snapshot and the JSON
// decoding needed to materialize engine messages. The expansion factor matches
// the conservative request-body decode reservation.
func conversationReplayBytes(items []conversationItem) int64 {
	var bytes int64
	for _, item := range items {
		bytes += conversationItemRetentionUsage(item).Bytes
	}
	return bytes * responsesReplayExpansionFactor
}

func anthropicBatchRetentionUsage(state *anthropicBatchState) retention.Usage {
	if state == nil {
		return retention.Usage{}
	}
	bytes := anthropicBatchRetentionOverhead + int64(len(state.results)+len(state.resultsURL)+len(state.base.ID))
	for _, id := range state.customIDs {
		bytes += int64(len(id)) + 16
	}
	return retention.Usage{Bytes: bytes}
}
