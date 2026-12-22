package httpserver

import (
	"net/http"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

type ruleView struct {
	ID string `json:"id"`
	ledger.RuleInput
	Version   int64     `json:"version"`
	ChangedBy string    `json:"changed_by"`
	ChangedAt time.Time `json:"changed_at"`
}

// suggestionView names the rule or has the numbers behind a category.
type suggestionView struct {
	RuleID       string   `json:"rule_id,omitempty"`
	Others       []string `json:"other_rule_ids"`
	Counterparty string   `json:"counterparty,omitempty"`
	Tags         []string `json:"tags"`
	CategoryID   string   `json:"category_id,omitempty"`
	ByRule       bool     `json:"by_rule"`
	Count        int      `json:"count,omitempty"`
	Total        int      `json:"total,omitempty"`
}

func viewSuggestion(s *ledger.Suggestion) *suggestionView {
	if s == nil {
		return nil
	}
	return &suggestionView{s.RuleID, append([]string{}, s.Others...), s.Counterparty, append([]string{}, s.Tags...), s.CategoryID, s.ByRule, s.Count, s.Total}
}

func viewRule(r ledger.Rule) ruleView {
	v := ruleView{r.ID, ledger.RuleInput{Enabled: r.Enabled, Counterparty: r.Counterparty, Text: r.Text, AccountID: r.AccountID,
		CategoryID: r.CategoryID, SetCounterparty: r.SetCounterparty, Tags: append([]string{}, r.Tags...)}, r.Version, r.ChangedBy, r.ChangedAt}
	if r.Min.Currency() != "" {
		v.Min, v.Currency = r.Min.Decimal(), r.Min.Currency()
	}
	if r.Max.Currency() != "" {
		v.Max, v.Currency = r.Max.Decimal(), r.Max.Currency()
	}
	return v
}

// replyRules sends all rules in their order, also after a change.
func (a *api) replyRules(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope, status int, err error) {
	if err != nil {
		a.fail(w, err)
		return
	}
	rules, err := c.ledger.Rules(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	out := []ruleView{}
	for _, rule := range rules {
		out = append(out, viewRule(rule))
	}
	reply(w, status, out)
}

func (a *api) listRules(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	a.replyRules(w, r, c, scope, http.StatusOK, nil)
}

func (a *api) addRule(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		ledger.RuleInput
	}
	if !a.read(w, r, &in) {
		return
	}
	_, err := c.ledger.AddRule(r.Context(), scope, in.Operation, in.RuleInput)
	a.replyRules(w, r, c, scope, http.StatusCreated, err)
}

func (a *api) orderRules(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if !a.read(w, r, &in) {
		return
	}
	a.replyRules(w, r, c, scope, http.StatusOK, c.ledger.OrderRules(r.Context(), scope, in.IDs))
}

func (a *api) changeRule(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64 `json:"version"`
		ledger.RuleInput
	}
	if !a.read(w, r, &in) {
		return
	}
	a.replyRules(w, r, c, scope, http.StatusOK, c.ledger.ChangeRule(r.Context(), scope, r.PathValue("rule"), in.Version, in.RuleInput))
}

func (a *api) deleteRule(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64 `json:"version"`
	}
	if !a.read(w, r, &in) {
		return
	}
	a.replyRules(w, r, c, scope, http.StatusOK, c.ledger.DeleteRule(r.Context(), scope, r.PathValue("rule"), in.Version))
}

func (a *api) acceptSuggestions(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Review string `json:"review"`
	}
	if !a.read(w, r, &in) {
		return
	}
	review, err := c.ledger.AcceptSuggestions(r.Context(), scope, r.PathValue("import"), in.Review)
	a.replyImport(w, http.StatusOK, review, err)
}

func (a *api) getInbox(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	after, err := readCursor(r.URL.Query().Get("after"))
	if err != nil {
		a.fail(w, err)
		return
	}
	items, next, err := c.ledger.Inbox(r.Context(), scope, after)
	if err != nil {
		a.fail(w, err)
		return
	}
	type itemView struct {
		transactionView
		Suggestion *suggestionView `json:"suggestion,omitempty"`
	}
	out := struct {
		Transactions []itemView `json:"transactions"`
		Next         string     `json:"next,omitempty"`
	}{[]itemView{}, viewCursor(next)}
	for _, i := range items {
		out.Transactions = append(out.Transactions, itemView{viewTransaction(i.Transaction), viewSuggestion(i.Suggestion)})
	}
	reply(w, http.StatusOK, out)
}

func (a *api) categorize(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation    string               `json:"operation"`
		Transactions []ledger.Categorized `json:"transactions"`
	}
	if !a.read(w, r, &in) {
		return
	}
	if err := c.ledger.Categorize(r.Context(), scope, in.Operation, in.Transactions); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// askModel asks the language model of the space for a category. The answer
// only preselects one in the inbox; nothing is booked.
func (a *api) askModel(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	details, err := c.spaces.Get(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	answer, err := c.ledger.AskModel(r.Context(), scope, details.Details, a.model, r.PathValue("transaction"))
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, struct {
		Outcome    string `json:"outcome"`
		CategoryID string `json:"category_id,omitempty"`
	}{answer.Outcome, answer.CategoryID})
}
