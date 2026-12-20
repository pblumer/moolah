package httpserver

import (
	"net/http"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
)

type recurringView struct {
	ID string `json:"id"`
	recurring.Input
	Version   int64     `json:"version"`
	ChangedBy string    `json:"changed_by"`
	ChangedAt time.Time `json:"changed_at"`
	// Last is the newest payment that was recognized.
	Last *seriesPaymentView `json:"last,omitempty"`
}

type seriesPaymentView struct {
	TransactionID string      `json:"transaction_id"`
	Date          ledger.Date `json:"date"`
	Amount        string      `json:"amount"`
	Currency      string      `json:"currency"`
}

func viewSeriesPayment(p recurring.Payment) seriesPaymentView {
	return seriesPaymentView{p.TransactionID, p.Date, p.Amount.Decimal(), p.Amount.Currency()}
}

func viewRecurring(r recurring.Recurring, last *recurring.Payment) recurringView {
	v := recurringView{r.ID, recurring.Input{State: r.State, Counterparty: r.Counterparty, CategoryID: r.CategoryID, Interval: r.Interval,
		Due: r.Due, Amount: r.Amount.Decimal(), Currency: r.Amount.Currency()}, r.Version, r.ChangedBy, r.ChangedAt, nil}
	if last != nil {
		p := viewSeriesPayment(*last)
		v.Last = &p
	}
	return v
}

func (a *api) getRecurring(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	all, err := c.recurring.Overview(r.Context(), scope, ledger.Date(r.URL.Query().Get("today")))
	if err != nil {
		a.fail(w, err)
		return
	}
	type candidateView struct {
		Counterparty string              `json:"counterparty"`
		CategoryID   string              `json:"category_id"`
		Interval     int                 `json:"interval"`
		Due          ledger.Date         `json:"due"`
		Amount       string              `json:"amount"` // the last one
		Currency     string              `json:"currency"`
		Payments     []seriesPaymentView `json:"payments"`
	}
	type dueView struct {
		RecurringID string      `json:"recurring_id"`
		Date        ledger.Date `json:"date"`
	}
	out := struct {
		Confirmed  []recurringView `json:"confirmed"`
		Rejected   []recurringView `json:"rejected"`
		Candidates []candidateView `json:"candidates"`
		Due        []dueView       `json:"due"`
	}{[]recurringView{}, []recurringView{}, []candidateView{}, []dueView{}}
	for _, k := range all.Confirmed {
		out.Confirmed = append(out.Confirmed, viewRecurring(k.Recurring, k.Last))
	}
	for _, one := range all.Rejected {
		out.Rejected = append(out.Rejected, viewRecurring(one, nil))
	}
	for _, s := range all.Candidates {
		last := s.Last()
		v := candidateView{last.Counterparty, last.CategoryID, s.Interval, s.Due, last.Amount.Decimal(), last.Amount.Currency(), nil}
		for _, p := range s.Payments {
			v.Payments = append(v.Payments, viewSeriesPayment(p))
		}
		out.Candidates = append(out.Candidates, v)
	}
	for _, d := range all.Due {
		out.Due = append(out.Due, dueView{d.RecurringID, d.Date})
	}
	reply(w, http.StatusOK, out)
}

// done answers a change; the page then loads everything again.
func (a *api) done(w http.ResponseWriter, err error) {
	if err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) addRecurring(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string   `json:"operation"`
		Payments  []string `json:"payments"`
		recurring.Input
	}
	if !a.read(w, r, &in) {
		return
	}
	a.done(w, c.recurring.Add(r.Context(), scope, in.Operation, in.Input, in.Payments))
}

func (a *api) changeRecurring(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64 `json:"version"`
		recurring.Input
	}
	if !a.read(w, r, &in) {
		return
	}
	a.done(w, c.recurring.Change(r.Context(), scope, r.PathValue("recurring"), in.Version, in.Input))
}

func (a *api) deleteRecurring(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Version int64 `json:"version"`
	}
	if !a.read(w, r, &in) {
		return
	}
	a.done(w, c.recurring.Delete(r.Context(), scope, r.PathValue("recurring"), in.Version))
}

func (a *api) reserves(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	all, err := c.recurring.Reserves(r.Context(), scope, ledger.Date(r.URL.Query().Get("today")))
	if err != nil {
		a.fail(w, err)
		return
	}
	type reserveView struct {
		RecurringID  string      `json:"recurring_id"`
		Counterparty string      `json:"counterparty"`
		CategoryID   string      `json:"category_id"`
		AccountID    string      `json:"account_id"` // that paid last; empty if none was recognized
		Interval     int         `json:"interval"`
		Previous     ledger.Date `json:"previous"`
		Next         ledger.Date `json:"next"`
		Amount       string      `json:"amount"`
		Monthly      string      `json:"monthly"`
		Months       int         `json:"months"`
		Now          string      `json:"now"`
		Currency     string      `json:"currency"`
	}
	type totalView struct {
		Monthly  string `json:"monthly"`
		Now      string `json:"now"`
		Currency string `json:"currency"`
	}
	out := struct {
		Today    ledger.Date   `json:"today"`
		Reserves []reserveView `json:"reserves"`
		Totals   []totalView   `json:"totals"`
	}{all.Today, []reserveView{}, []totalView{}}
	for _, one := range all.Reserves {
		v := reserveView{one.ID, one.Counterparty, one.CategoryID, "", one.Interval, one.Previous, one.Next, one.Expected.Decimal(),
			one.Monthly.Decimal(), one.Months, one.Now.Decimal(), one.Expected.Currency()}
		if one.Last != nil {
			v.AccountID = one.Last.AccountID
		}
		out.Reserves = append(out.Reserves, v)
	}
	for _, t := range all.Totals {
		out.Totals = append(out.Totals, totalView{t.Monthly.Decimal(), t.Now.Decimal(), t.Monthly.Currency()})
	}
	reply(w, http.StatusOK, out)
}
