package ledger

import (
	"context"
	"errors"

	"github.com/pblumer/moolah/internal/localmodel"
	"github.com/pblumer/moolah/internal/space"
)

// What became of asking a language model (M5.7).
const (
	ModelSuggested   = "suggested"   // it named one of the categories
	ModelNone        = "none"        // it answered, but with none of them
	ModelUnreachable = "unreachable" // missing, too slow, or no usable answer
	ModelOff         = "off"         // the space has no model
)

// ErrNotInInbox: the transaction needs no category, or a person does not
// see it.
var ErrNotInInbox = errors.New("the transaction already has its categories")

// Asker asks a model; localmodel.Client does.
type Asker interface {
	Choose(ctx context.Context, address, model string, q localmodel.Question) (int, error)
}

// ModelAnswer is a suggestion, never a booking: a person confirms it in the
// inbox like any other.
type ModelAnswer struct {
	Outcome    string
	CategoryID string // of this space, only if Outcome is ModelSuggested
}

// AskModel asks the model of the space for a category of a transaction in
// the inbox. Only people who may categorize ask; agents never do. The model
// sees the date, amount, currency, counterparty and note of the transaction
// and the names of the open categories of its type in this space, nothing
// else. What it answers can only select one of those.
func (s *Service) AskModel(ctx context.Context, scope space.Scope, details space.Details, asker Asker, transactionID string) (ModelAnswer, error) {
	if !scope.CanAsPerson(space.Post) {
		return ModelAnswer{}, space.ErrForbidden
	}
	h, err := s.Transaction(ctx, scope, transactionID)
	if err != nil {
		return ModelAnswer{}, err
	}
	accounts, err := s.store.Accounts(ctx, scope)
	if err != nil {
		return ModelAnswer{}, err
	}
	byID := map[string]Account{}
	for _, a := range accounts {
		byID[a.ID] = a
	}
	open := false
	for _, p := range h.Parts {
		open = open || byID[p.CategoryID].Uncategorized
	}
	if h.Deleted || !open || (h.Kind != Spending && h.Kind != Earning) {
		return ModelAnswer{}, ErrNotInInbox
	}
	if details.ModelAddress == "" {
		return ModelAnswer{Outcome: ModelOff}, nil
	}
	wanted := Expense
	if h.Kind == Earning {
		wanted = Income
	}
	q := localmodel.Question{Date: string(h.Date), Amount: h.Amount.Decimal(), Currency: h.Amount.Currency(),
		Counterparty: h.Labels.Counterparty, Text: h.Labels.Note}
	if h.Kind == Spending {
		q.Amount = "-" + q.Amount
	}
	var ids []string
	for _, a := range accounts {
		if a.Kind != Category || a.Type != wanted || a.Closed || a.Uncategorized || len(ids) == localmodel.MaxCategories {
			continue
		}
		name := a.Name
		if parent, ok := byID[a.ParentID]; ok {
			name = parent.Name + " / " + a.Name
		}
		ids, q.Categories = append(ids, a.ID), append(q.Categories, name)
	}
	answer := ModelAnswer{Outcome: ModelNone}
	outcome := "success"
	switch i, err := asker.Choose(ctx, details.ModelAddress, details.ModelName, q); {
	case err != nil:
		answer.Outcome, outcome = ModelUnreachable, "failure"
	case i >= 0 && i < len(ids):
		answer = ModelAnswer{ModelSuggested, ids[i]}
	}
	if err := s.store.AuditModel(ctx, scope, h.ID, outcome); err != nil {
		return ModelAnswer{}, err
	}
	return answer, nil
}
