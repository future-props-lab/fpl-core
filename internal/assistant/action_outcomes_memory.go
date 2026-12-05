package assistant

import (
	"encoding/json"
	"sync"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/fault"
)

type actionOutcomeMemory struct {
	mu      sync.Mutex
	pending map[string]actionOutcomeReceipt
}

func (s *Store) rememberActionOutcome(receipt actionOutcomeReceipt) error {
	s.actionOutcomes.mu.Lock()
	defer s.actionOutcomes.mu.Unlock()
	if prior, exists := s.actionOutcomes.pending[receipt.ActionID]; exists && !sameActionOutcome(prior, receipt) {
		return fault.New(409, "action_outcome_conflict", "内存中已有不同的动作确认结果")
	}
	if s.actionOutcomes.pending == nil {
		s.actionOutcomes.pending = map[string]actionOutcomeReceipt{}
	}
	receipt.Result = append(json.RawMessage{}, receipt.Result...)
	s.actionOutcomes.pending[receipt.ActionID] = receipt
	return nil
}
func (s *Store) actionOutcomePending(id string) (actionOutcomeReceipt, bool) {
	s.actionOutcomes.mu.Lock()
	defer s.actionOutcomes.mu.Unlock()
	receipt, exists := s.actionOutcomes.pending[id]
	return receipt, exists
}
func (s *Store) forgetActionOutcome(receipt actionOutcomeReceipt) {
	s.actionOutcomes.mu.Lock()
	defer s.actionOutcomes.mu.Unlock()
	if prior, exists := s.actionOutcomes.pending[receipt.ActionID]; exists && sameActionOutcome(prior, receipt) {
		delete(s.actionOutcomes.pending, receipt.ActionID)
	}
}
func (s *Store) pendingActionOutcomes() []actionOutcomeReceipt {
	s.actionOutcomes.mu.Lock()
	defer s.actionOutcomes.mu.Unlock()
	result := make([]actionOutcomeReceipt, 0, len(s.actionOutcomes.pending))
	for _, receipt := range s.actionOutcomes.pending {
		result = append(result, receipt)
	}
	return result
}

// OutcomePending only describes a retained observation. It cannot authorize an
// effect, and it is not a claim that either durable store accepted the result.
func (o OwnedAction) OutcomePending() bool {
	if o.records.store == nil {
		return false
	}
	_, exists := o.records.store.actionOutcomePending(o.id)
	return exists
}
