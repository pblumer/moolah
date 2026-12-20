package httpserver

import (
	"net/http"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

type dueView struct {
	RecurringID  string      `json:"recurring_id"`
	Counterparty string      `json:"counterparty"`
	Date         ledger.Date `json:"date"`
	Amount       string      `json:"amount"`
}

type estimateView struct {
	Happened yearView  `json:"happened"`
	Budget   *yearView `json:"budget,omitempty"`
	Planned  *yearView `json:"planned,omitempty"`
	Usual    *yearView `json:"usual,omitempty"`
}

func viewEstimate(r forecast.Row) (v estimateView, err error) {
	if v.Happened, err = viewYear(r.Happened); err != nil {
		return v, err
	}
	for _, part := range []struct {
		from *budget.Year
		to   **yearView
	}{{r.Budget, &v.Budget}, {r.Planned, &v.Planned}, {r.Usual, &v.Usual}} {
		if part.from == nil {
			continue
		}
		year, err := viewYear(*part.from)
		if err != nil {
			return v, err
		}
		*part.to = &year
	}
	return v, nil
}

// forecast calculates only. It is a POST like the proposal of a budget, so
// that the settings are not in the address.
func (a *api) forecast(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in forecast.Settings
	if !a.read(w, r, &in) {
		return
	}
	f, err := c.forecasts.Year(r.Context(), scope, in)
	if err != nil {
		a.fail(w, err)
		return
	}
	type monthView struct {
		Month    string   `json:"month"`
		Open     bool     `json:"open"`
		Missing  []string `json:"missing"`
		Budgeted bool     `json:"budgeted"`
	}
	type rowView struct {
		CategoryID string          `json:"category_id,omitempty"`
		Movement   budget.Movement `json:"movement,omitempty"`
		estimateView
		Due []dueView `json:"due"`
	}
	type missingView struct {
		Currency string `json:"currency"`
		flowView
	}
	out := struct {
		Method   int                     `json:"method"`
		Settings forecast.Settings       `json:"settings"`
		Currency string                  `json:"currency"`
		Months   []monthView             `json:"months"`
		Rows     []rowView               `json:"rows"`
		Totals   map[string]estimateView `json:"totals"`
		Missing  []missingView           `json:"missing"`
		Basis    budget.Proposal         `json:"basis"`
	}{f.Method, f.Settings, f.Currency, nil, []rowView{}, map[string]estimateView{}, []missingView{}, f.Basis}
	for _, m := range f.Months {
		out.Months = append(out.Months, monthView{m.Month, m.Open, append([]string{}, m.Missing...), m.Budgeted})
	}
	for _, r := range f.Rows {
		estimate, err := viewEstimate(r)
		if err != nil {
			a.fail(w, err)
			return
		}
		row := rowView{r.CategoryID, r.Movement, estimate, []dueView{}}
		for _, d := range r.Due {
			row.Due = append(row.Due, dueView{d.RecurringID, d.Counterparty, d.Date, d.Amount.Decimal()})
		}
		out.Rows = append(out.Rows, row)
	}
	for name, r := range map[string]forecast.Row{"income": f.Totals.Income, "expenses": f.Totals.Expenses, "sent": f.Totals.Sent,
		"received": f.Totals.Received, "left": f.Totals.Left} {
		if out.Totals[name], err = viewEstimate(r); err != nil {
			a.fail(w, err)
			return
		}
	}
	for _, m := range f.Missing {
		out.Missing = append(out.Missing, missingView{m.Currency, viewFlow(m.Flow)})
	}
	reply(w, http.StatusOK, out)
}
