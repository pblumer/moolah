package httpserver

import (
	"net/http"
	"time"

	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/space"
)

// maxBudgetBytes is enough for a thousand lines.
const maxBudgetBytes = 512 << 10

type revisionView struct {
	ID        string       `json:"id"`
	Number    int          `json:"number"`
	State     budget.State `json:"state"`
	Version   int64        `json:"version"`
	CreatedBy string       `json:"created_by"`
	CreatedAt time.Time    `json:"created_at"`
	AdoptedBy string       `json:"adopted_by,omitempty"`
	AdoptedAt *time.Time   `json:"adopted_at,omitempty"`
}

// yearView has twelve amounts and their sum.
type yearView struct {
	Amounts []string `json:"amounts"`
	Total   string   `json:"total"`
}

func viewRevision(r budget.About) revisionView {
	v := revisionView{r.ID, r.Number, r.State, r.Version, r.CreatedBy, r.CreatedAt, r.AdoptedBy, nil}
	if !r.AdoptedAt.IsZero() {
		v.AdoptedAt = &r.AdoptedAt
	}
	return v
}

func viewYear(y budget.Year) (v yearView, err error) {
	for _, a := range y {
		v.Amounts = append(v.Amounts, a.Decimal())
	}
	sum, err := y.Total()
	v.Total = sum.Decimal()
	return v, err
}

func (a *api) listBudgets(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	budgets, err := c.budgets.Budgets(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	type view struct {
		First     string         `json:"first_month"`
		Currency  string         `json:"currency"`
		Revisions []revisionView `json:"revisions"`
	}
	out := []view{}
	for _, b := range budgets {
		v := view{b.First, b.Currency, nil}
		for _, r := range b.Revisions {
			v.Revisions = append(v.Revisions, viewRevision(r))
		}
		out = append(out, v)
	}
	reply(w, http.StatusOK, out)
}

func (a *api) replyBudget(w http.ResponseWriter, status int, r budget.Revision, err error) {
	if err != nil {
		a.fail(w, err)
		return
	}
	type lineView struct {
		CategoryID string          `json:"category_id,omitempty"`
		Movement   budget.Movement `json:"movement,omitempty"`
		yearView
	}
	out := struct {
		revisionView
		First    string              `json:"first_month"`
		Currency string              `json:"currency"`
		Lines    []lineView          `json:"lines"`
		Totals   map[string]yearView `json:"totals"`
	}{viewRevision(r.About), r.First, r.Currency, []lineView{}, map[string]yearView{}}
	for _, l := range r.Lines {
		year, err := viewYear(l.Amounts)
		if err != nil {
			a.fail(w, err)
			return
		}
		out.Lines = append(out.Lines, lineView{l.CategoryID, l.Movement, year})
	}
	for name, y := range map[string]budget.Year{"income": r.Totals.Income, "expenses": r.Totals.Expenses, "sent": r.Totals.Sent,
		"received": r.Totals.Received, "left": r.Totals.Left} {
		if out.Totals[name], err = viewYear(y); err != nil {
			a.fail(w, err)
			return
		}
	}
	reply(w, status, out)
}

func (a *api) getBudget(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	revision, err := c.budgets.Revision(r.Context(), scope, r.PathValue("budget"))
	a.replyBudget(w, http.StatusOK, revision, err)
}

func (a *api) startBudget(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		First     string `json:"first_month"`
		CopyOf    string `json:"copy_of"`
	}
	if !a.read(w, r, &in) {
		return
	}
	revision, err := c.budgets.Start(r.Context(), scope, in.Operation, in.First, in.CopyOf)
	a.replyBudget(w, http.StatusCreated, revision, err)
}

func (a *api) saveBudget(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64              `json:"version"`
		Lines   []budget.LineInput `json:"lines"`
	}
	if !a.readUpTo(w, r, &in, maxBudgetBytes) {
		return
	}
	revision, err := c.budgets.Save(r.Context(), scope, r.PathValue("budget"), in.Version, in.Lines)
	a.replyBudget(w, http.StatusOK, revision, err)
}

func (a *api) discardBudget(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64 `json:"version"`
	}
	if !a.read(w, r, &in) {
		return
	}
	if err := c.budgets.Discard(r.Context(), scope, r.PathValue("budget"), in.Version); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) adoptBudget(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		Version   int64  `json:"version"`
	}
	if !a.read(w, r, &in) {
		return
	}
	revision, err := c.budgets.Adopt(r.Context(), scope, in.Operation, r.PathValue("budget"), in.Version)
	a.replyBudget(w, http.StatusOK, revision, err)
}

type valuesView struct {
	Planned    string `json:"planned"`
	Actual     string `json:"actual"`
	Difference string `json:"difference"` // actual less planned
}

type pairView struct {
	Month  valuesView `json:"month"`
	ToDate valuesView `json:"to_date"`
}

func viewPair(p budget.Pair) pairView {
	view := func(v budget.Values) valuesView {
		return valuesView{v.Planned.Decimal(), v.Actual.Decimal(), v.Difference.Decimal()}
	}
	return pairView{view(p.Month), view(p.ToDate)}
}

type flowView struct {
	Income   string `json:"income"`
	Expenses string `json:"expenses"`
	Sent     string `json:"sent"`
	Received string `json:"received"`
}

func viewFlow(f budget.Flow) flowView {
	return flowView{f.Income.Decimal(), f.Expenses.Decimal(), f.Sent.Decimal(), f.Received.Decimal()}
}

func (a *api) compareBudget(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	compared, err := c.budgets.Compare(r.Context(), scope, r.PathValue("budget"), r.PathValue("until"))
	if err != nil {
		a.fail(w, err)
		return
	}
	type rowView struct {
		CategoryID string          `json:"category_id,omitempty"`
		Movement   budget.Movement `json:"movement,omitempty"`
		Budgeted   bool            `json:"budgeted"`
		pairView
	}
	type missingView struct {
		Currency string   `json:"currency"`
		Month    flowView `json:"month"`
		ToDate   flowView `json:"to_date"`
	}
	out := struct {
		First    string              `json:"first_month"`
		Month    string              `json:"month"`
		Currency string              `json:"currency"`
		Rows     []rowView           `json:"rows"`
		Totals   map[string]pairView `json:"totals"`
		Missing  []missingView       `json:"missing"`
	}{compared.First, compared.Month, compared.Currency, []rowView{}, map[string]pairView{
		"income": viewPair(compared.Income), "expenses": viewPair(compared.Expenses), "sent": viewPair(compared.Sent),
		"received": viewPair(compared.Received), "left": viewPair(compared.Left)}, []missingView{}}
	for _, row := range compared.Rows {
		out.Rows = append(out.Rows, rowView{row.CategoryID, row.Movement, row.Budgeted, viewPair(row.Pair)})
	}
	for _, m := range compared.Missing {
		out.Missing = append(out.Missing, missingView{m.Currency, viewFlow(m.Month), viewFlow(m.ToDate)})
	}
	reply(w, http.StatusOK, out)
}
