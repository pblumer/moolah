package httpserver

import (
	"net/http"
	"time"

	"github.com/pblumer/moolah/internal/goal"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

type goalView struct {
	ID string `json:"id"`
	goal.Input
	Version   int64     `json:"version"`
	ChangedBy string    `json:"changed_by"`
	ChangedAt time.Time `json:"changed_at"`
	Saved     string    `json:"saved"`
	Missing   string    `json:"missing"`
	Months    int       `json:"months"`
	PerMonth  *string   `json:"per_month"`
}

func (a *api) getGoals(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	o, err := c.goals.List(r.Context(), scope, ledger.Date(r.URL.Query().Get("today")))
	if err != nil {
		a.fail(w, err)
		return
	}
	type overView struct {
		AccountID string `json:"account_id"`
		Assigned  string `json:"assigned"`
		Balance   string `json:"balance"`
	}
	out := struct {
		Today    ledger.Date `json:"today"`
		Currency string      `json:"currency"`
		Goals    []goalView  `json:"goals"`
		Over     []overView  `json:"over"`
		Money    string      `json:"money"`
		LeftOut  []string    `json:"left_out"`
		Reserved string      `json:"reserved"`
		Assigned string      `json:"assigned"`
		Free     string      `json:"free"`
		PerMonth string      `json:"per_month"`
		Left     *string     `json:"left"`
		Estimate string      `json:"estimate"`
	}{o.Today, o.Currency, []goalView{}, []overView{}, o.Money.Decimal(), o.LeftOut, o.Reserved.Decimal(), o.Assigned.Decimal(),
		o.Free.Decimal(), o.PerMonth.Decimal(), decimal(o.Left), o.Estimate}
	for _, p := range o.Goals {
		in := goal.Input{Name: p.Name, Amount: p.Target.Decimal(), Currency: p.Target.Currency(), Due: p.Due, AccountID: p.AccountID, Parts: []goal.PartInput{}}
		for _, part := range p.Parts {
			in.Parts = append(in.Parts, goal.PartInput{AccountID: part.AccountID, Amount: part.Amount.Decimal()})
		}
		out.Goals = append(out.Goals, goalView{p.ID, in, p.Version, p.ChangedBy, p.ChangedAt, p.Saved.Decimal(), p.Missing.Decimal(), p.Months, decimal(p.PerMonth)})
	}
	for _, one := range o.Over {
		out.Over = append(out.Over, overView{one.AccountID, one.Assigned.Decimal(), one.Balance.Decimal()})
	}
	reply(w, http.StatusOK, out)
}

func (a *api) addGoal(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		goal.Input
	}
	if !a.read(w, r, &in) {
		return
	}
	id, err := c.goals.Add(r.Context(), scope, in.Operation, in.Input)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *api) changeGoal(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64 `json:"version"`
		goal.Input
	}
	if !a.read(w, r, &in) {
		return
	}
	a.done(w, c.goals.Change(r.Context(), scope, r.PathValue("goal"), in.Version, in.Input))
}

func (a *api) deleteGoal(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64 `json:"version"`
	}
	if !a.read(w, r, &in) {
		return
	}
	a.done(w, c.goals.Delete(r.Context(), scope, r.PathValue("goal"), in.Version))
}
