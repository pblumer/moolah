package httpserver

import (
	"net/http"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/unusual"
)

type findingView struct {
	Kind          unusual.Kind `json:"kind"`
	Subject       string       `json:"subject"`
	TransactionID string       `json:"transaction_id"`
	RecurringID   string       `json:"recurring_id"`
	Date          ledger.Date  `json:"date"`
	AccountID     string       `json:"account_id"`
	Counterparty  string       `json:"counterparty"`
	CategoryID    string       `json:"category_id"`
	Amount        string       `json:"amount"`
	Currency      string       `json:"currency"`
	Usual         *string      `json:"usual"`
	Low           *string      `json:"low"`
	Count         int          `json:"count"`
	Other         string       `json:"other"`
	Recorded      ledger.Date  `json:"recorded"`
}

func viewFinding(f unusual.Finding) findingView {
	v := findingView{f.Kind, f.Subject, f.TransactionID, f.RecurringID, f.Date, f.AccountID, f.Counterparty, f.CategoryID,
		f.Amount.Decimal(), f.Amount.Currency(), nil, nil, f.Count, f.Other, f.Recorded}
	if f.Usual != nil {
		usual := f.Usual.Decimal()
		v.Usual = &usual
	}
	if f.Low != nil {
		low := f.Low.Decimal()
		v.Low = &low
	}
	return v
}

func (a *api) getUnusual(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	list, err := c.unusual.List(r.Context(), scope, ledger.Date(r.URL.Query().Get("today")))
	if err != nil {
		a.fail(w, err)
		return
	}
	out := struct {
		Today    ledger.Date   `json:"today"`
		Window   int           `json:"window"`
		Findings []findingView `json:"findings"`
		Fine     []findingView `json:"fine"`
	}{list.Today, unusual.Window, []findingView{}, []findingView{}}
	for _, f := range list.Findings {
		out.Findings = append(out.Findings, viewFinding(f))
	}
	for _, f := range list.Fine {
		out.Fine = append(out.Fine, viewFinding(f))
	}
	reply(w, http.StatusOK, out)
}

func (a *api) setFine(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Today   ledger.Date  `json:"today"`
		Kind    unusual.Kind `json:"kind"`
		Subject string       `json:"subject"`
		Fine    bool         `json:"fine"`
	}
	if !a.read(w, r, &in) {
		return
	}
	a.done(w, c.unusual.SetFine(r.Context(), scope, in.Today, in.Kind, in.Subject, in.Fine))
}
