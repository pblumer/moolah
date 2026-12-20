package httpserver

import (
	"net/http"
	"strconv"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

// Exports are POST requests, because they leave a trace and so must come from
// the page itself.

func (a *api) exportTransactions(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		From ledger.Date `json:"from"`
		To   ledger.Date `json:"to"`
	}
	if !a.read(w, r, &in) {
		return
	}
	a.replyFile(w, r, "transactions.csv", func() ([]byte, error) {
		return c.exports.Transactions(r.Context(), scope, in.From, in.To)
	})
}

func (a *api) exportBudget(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	if !a.read(w, r, &struct{}{}) {
		return
	}
	a.replyFile(w, r, "budget.csv", func() ([]byte, error) {
		return c.exports.Budget(r.Context(), scope, r.PathValue("budget"))
	})
}

// replyFile makes one file at a time, like for uploads.
func (a *api) replyFile(w http.ResponseWriter, r *http.Request, name string, make func() ([]byte, error)) {
	done := a.upload(r)
	if done == nil {
		return
	}
	content, err := make()
	done()
	if err != nil {
		a.fail(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("Content-Length", strconv.Itoa(len(content)))
	_, _ = w.Write(content)
}
