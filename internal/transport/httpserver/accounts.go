package httpserver

import (
	"net/http"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

type accountView struct {
	ID       string      `json:"id"`
	Kind     ledger.Kind `json:"kind"`
	Currency string      `json:"currency"`
	ledger.Details
	Closed  bool   `json:"closed"`
	Version int64  `json:"version"`
	Balance string `json:"balance"` // decimal; debts are negative
}

type categoryView struct {
	ID       string      `json:"id"`
	Type     ledger.Type `json:"type"`
	Name     string      `json:"name"`
	ParentID string      `json:"parent_id,omitempty"`
	Closed   bool        `json:"closed"`
	Version  int64       `json:"version"`
	// Uncategorized marks the category for imported rows without one.
	Uncategorized bool `json:"uncategorized,omitempty"`
}

func viewCategory(a ledger.Account) categoryView {
	return categoryView{a.ID, a.Type, a.Name, a.ParentID, a.Closed, a.Version, a.Uncategorized}
}

// today is the calendar day of the person.
func today(c caller) (ledger.Date, error) {
	zone, err := time.LoadLocation(c.person.TimeZone)
	if err != nil {
		return "", err
	}
	return ledger.Date(time.Now().In(zone).Format(time.DateOnly)), nil
}

// accountViews adds the balances of today.
func (a *api) accountViews(r *http.Request, c caller, scope space.Scope, accounts ...ledger.Account) ([]accountView, error) {
	day, err := today(c)
	if err != nil {
		return nil, err
	}
	balances, err := c.ledger.Balances(r.Context(), scope, day)
	if err != nil {
		return nil, err
	}
	out := []accountView{}
	for _, acc := range accounts {
		if acc.Kind != ledger.Bank && acc.Kind != ledger.Cash && acc.Kind != ledger.Card {
			continue
		}
		total, err := money.New(0, acc.Currency)
		if err != nil {
			return nil, err
		}
		for _, amount := range balances[acc.ID] {
			if total, err = total.Add(amount); err != nil {
				return nil, err
			}
		}
		out = append(out, accountView{acc.ID, acc.Kind, acc.Currency, acc.Details, acc.Closed, acc.Version, total.Decimal()})
	}
	return out, nil
}

func (a *api) listAccounts(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	accounts, err := c.ledger.Accounts(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	views, err := a.accountViews(r, c, scope, accounts...)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, views)
}

func (a *api) listCategories(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	accounts, err := c.ledger.Accounts(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	out := []categoryView{}
	for _, acc := range accounts {
		if acc.Kind == ledger.Category {
			out = append(out, viewCategory(acc))
		}
	}
	reply(w, http.StatusOK, out)
}

func (a *api) createAccount(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string      `json:"operation"`
		Kind      ledger.Kind `json:"kind"`
		Currency  string      `json:"currency"`
		ledger.Details
		Opening     string      `json:"opening_balance"`
		OpeningDate ledger.Date `json:"opening_date"`
	}
	if !a.read(w, r, &in) {
		return
	}
	opening, err := money.Parse(in.Opening, in.Currency)
	if err != nil {
		a.fail(w, err)
		return
	}
	created, err := c.ledger.CreateAccount(r.Context(), scope, in.Operation, ledger.NewAccount{
		Kind: in.Kind, Currency: in.Currency, Details: in.Details, Opening: opening, OpeningDate: in.OpeningDate})
	a.replyAccount(w, r, c, scope, http.StatusCreated, created, err)
}

func (a *api) createCategory(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string      `json:"operation"`
		Type      ledger.Type `json:"type"`
		Name      string      `json:"name"`
		ParentID  string      `json:"parent_id"`
	}
	if !a.read(w, r, &in) {
		return
	}
	created, err := c.ledger.CreateCategory(r.Context(), scope, in.Operation, in.Type, in.Name, in.ParentID)
	a.replyAccount(w, r, c, scope, http.StatusCreated, created, err)
}

func (a *api) addStarterCategories(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	if err := c.ledger.AddStarterCategories(r.Context(), scope, c.person.Locale); err != nil {
		a.fail(w, err)
		return
	}
	a.listCategories(w, r, c, scope)
}

func (a *api) updateAccount(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64 `json:"version"`
		ledger.Details
	}
	if !a.read(w, r, &in) {
		return
	}
	updated, err := c.ledger.UpdateAccount(r.Context(), scope, r.PathValue("account"), in.Version, in.Details)
	a.replyAccount(w, r, c, scope, http.StatusOK, updated, err)
}

func (a *api) setAccountState(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version   int64 `json:"version"`
		Closed    bool  `json:"closed"`
		Confirmed bool  `json:"confirmed"` // close although there is a balance
	}
	if !a.read(w, r, &in) {
		return
	}
	updated, err := c.ledger.SetClosed(r.Context(), scope, r.PathValue("account"), in.Version, in.Closed, in.Confirmed)
	a.replyAccount(w, r, c, scope, http.StatusOK, updated, err)
}

// replyAccount sends an account or category in its own form.
func (a *api) replyAccount(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope, status int, acc ledger.Account, err error) {
	if err != nil {
		a.fail(w, err)
		return
	}
	if acc.Kind == ledger.Category {
		reply(w, status, viewCategory(acc))
		return
	}
	views, err := a.accountViews(r, c, scope, acc)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, status, views[0])
}
