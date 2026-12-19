package httpserver

import (
	"net/http"
	"strings"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

type partView struct {
	CategoryID string `json:"category_id"`
	Amount     string `json:"amount"`
}

type transactionView struct {
	ID          string           `json:"id"`
	Version     string           `json:"version"`
	Kind        ledger.EntryKind `json:"kind"`
	Date        ledger.Date      `json:"date"`
	AccountID   string           `json:"account_id"`
	ToAccountID string           `json:"to_account_id,omitempty"`
	Currency    string           `json:"currency"`
	Amount      string           `json:"amount"`
	ToAmount    *moneyView       `json:"to_amount,omitempty"` // of an exchange
	Original    *moneyView       `json:"original,omitempty"`  // paid abroad
	Parts       []partView       `json:"parts"`
	Refunds     string           `json:"refunds,omitempty"`
	Corrected   bool             `json:"corrected"`
	Deleted     bool             `json:"deleted"`
	Link        ledger.LinkState `json:"link,omitempty"` // of movements
	Labels      *labelsView      `json:"labels,omitempty"`
}

type labelsView struct {
	Revision     int64    `json:"revision"`
	Note         string   `json:"note"`
	Counterparty string   `json:"counterparty"`
	Tags         []string `json:"tags"`
}

// viewLabels returns nil if there never were any.
func viewLabels(l ledger.Labels) *labelsView {
	if l.Revision == 0 {
		return nil
	}
	return &labelsView{l.Revision, l.Note, l.Counterparty, append([]string{}, l.Tags...)}
}

type labelChangeView struct {
	labelsView
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

type itemView struct {
	transactionView
	Change  string `json:"change"`            // of the balance of the account
	Balance string `json:"balance,omitempty"` // afterwards; not for deleted ones
}

type versionView struct {
	transactionView
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	EndedBy   string     `json:"ended_by,omitempty"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
}

type historyView struct {
	transactionView
	Versions     []versionView     `json:"versions"`
	LabelChanges []labelChangeView `json:"label_changes"`
	RefundedBy   []transactionView `json:"refunded_by"`
	Other        *otherView        `json:"other,omitempty"`
}

// otherView is only present for people with access to the other space.
type otherView struct {
	SpaceID       string `json:"space_id"`
	TransactionID string `json:"transaction_id"`
	CanChange     bool   `json:"can_change"`
}

type candidateView struct {
	transactionView
	SpaceID     string `json:"space_id"`
	AccountName string `json:"account_name"`
}

type moneyView struct {
	Currency string `json:"currency"`
	Amount   string `json:"amount"`
}

// viewMoney returns nil if there is no amount.
func viewMoney(a money.Amount) *moneyView {
	if a.Currency() == "" {
		return nil
	}
	return &moneyView{a.Currency(), a.Decimal()}
}

func viewParts(parts []ledger.Part) []partView {
	out := []partView{}
	for _, p := range parts {
		out = append(out, partView{p.CategoryID, p.Amount.Decimal()})
	}
	return out
}

func viewTransaction(t ledger.Transaction) transactionView {
	return transactionView{t.ID, t.Version, t.Kind, t.Date, t.AccountID, t.ToAccountID, t.Amount.Currency(), t.Amount.Decimal(),
		viewMoney(t.ToAmount), viewMoney(t.Original), viewParts(t.Parts), t.Refunds, t.Corrected, t.Deleted, t.Link, viewLabels(t.Labels)}
}

func (a *api) replyTransaction(w http.ResponseWriter, status int, h ledger.History, err error) {
	if err != nil {
		a.fail(w, err)
		return
	}
	out := historyView{transactionView: viewTransaction(h.Transaction), RefundedBy: []transactionView{}, LabelChanges: []labelChangeView{}}
	for _, c := range h.LabelChanges {
		out.LabelChanges = append(out.LabelChanges, labelChangeView{*viewLabels(c.Labels), c.By, c.At})
	}
	for _, v := range h.Versions {
		view := versionView{transactionView: viewTransaction(v.Transaction), CreatedBy: v.By, CreatedAt: v.At, EndedBy: v.EndedBy}
		if !v.EndedAt.IsZero() {
			view.EndedAt = &v.EndedAt
		}
		out.Versions = append(out.Versions, view)
	}
	for _, refund := range h.RefundedBy {
		out.RefundedBy = append(out.RefundedBy, viewTransaction(refund))
	}
	if h.Other != nil {
		out.Other = &otherView{h.Other.SpaceID, h.Other.TransactionID, h.Other.CanChange}
	}
	reply(w, status, out)
}

func (a *api) getTransaction(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	h, err := c.ledger.Transaction(r.Context(), scope, r.PathValue("transaction"))
	a.replyTransaction(w, http.StatusOK, h, err)
}

func (a *api) recordTransaction(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		ledger.Input
	}
	if !a.read(w, r, &in) {
		return
	}
	h, err := c.ledger.Record(r.Context(), scope, in.Operation, in.Input)
	a.replyTransaction(w, http.StatusCreated, h, err)
}

func (a *api) correctTransaction(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		Version   string `json:"version"`
		ledger.Input
	}
	if !a.read(w, r, &in) {
		return
	}
	h, err := c.ledger.Correct(r.Context(), scope, in.Operation, r.PathValue("transaction"), in.Version, in.Input)
	a.replyTransaction(w, http.StatusOK, h, err)
}

func (a *api) deleteTransaction(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		Version   string `json:"version"`
	}
	if !a.read(w, r, &in) {
		return
	}
	h, err := c.ledger.Delete(r.Context(), scope, in.Operation, r.PathValue("transaction"), in.Version)
	a.replyTransaction(w, http.StatusOK, h, err)
}

func (a *api) listCandidates(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	candidates, err := c.ledger.Candidates(r.Context(), scope, r.PathValue("transaction"))
	if err != nil {
		a.fail(w, err)
		return
	}
	out := []candidateView{}
	for _, one := range candidates {
		out = append(out, candidateView{viewTransaction(one.Transaction), one.SpaceID, one.AccountName})
	}
	reply(w, http.StatusOK, out)
}

func (a *api) linkMovement(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		Version   string `json:"version"`
		Other     struct {
			SpaceID       string `json:"space_id"`
			TransactionID string `json:"transaction_id"`
			Version       string `json:"version"`
		} `json:"other"`
		Confirmed bool `json:"confirmed"` // link although amounts or dates differ
	}
	if !a.read(w, r, &in) {
		return
	}
	h, err := c.ledger.Connect(r.Context(), scope, in.Operation, r.PathValue("transaction"), in.Version,
		in.Other.SpaceID, in.Other.TransactionID, in.Other.Version, in.Confirmed)
	a.replyTransaction(w, http.StatusOK, h, err)
}

func (a *api) unlinkMovement(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		Version   string `json:"version"`
	}
	if !a.read(w, r, &in) {
		return
	}
	h, err := c.ledger.Disconnect(r.Context(), scope, in.Operation, r.PathValue("transaction"), in.Version)
	a.replyTransaction(w, http.StatusOK, h, err)
}

func readCursor(text string) (*ledger.Cursor, error) {
	if text == "" {
		return nil, nil
	}
	day, id, _ := strings.Cut(text, "/")
	date, err := ledger.ParseDate(day)
	return &ledger.Cursor{Date: date, TransactionID: id}, err
}

func viewCursor(c *ledger.Cursor) string {
	if c == nil {
		return ""
	}
	return string(c.Date) + "/" + c.TransactionID
}

func (a *api) setLabels(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		Revision  int64  `json:"revision"`
		ledger.LabelInput
	}
	if !a.read(w, r, &in) {
		return
	}
	h, err := c.ledger.SetLabels(r.Context(), scope, in.Operation, r.PathValue("transaction"), in.Revision, in.LabelInput)
	a.replyTransaction(w, http.StatusOK, h, err)
}

func (a *api) listLabels(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	names, err := c.ledger.LabelNames(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, map[string][]string{"counterparties": append([]string{}, names.Counterparties...), "tags": append([]string{}, names.Tags...)})
}

// search takes the same cursor as listTransactions.
func (a *api) search(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	q := r.URL.Query()
	after, err := readCursor(q.Get("after"))
	if err != nil {
		a.fail(w, err)
		return
	}
	found, next, err := c.ledger.Search(r.Context(), scope, ledger.Query{Text: q.Get("text"), From: ledger.Date(q.Get("from")), To: ledger.Date(q.Get("to")),
		Min: q.Get("min"), Max: q.Get("max"), AccountID: q.Get("account"), CategoryID: q.Get("category"),
		Counterparty: q.Get("counterparty"), Tag: q.Get("tag")}, after)
	if err != nil {
		a.fail(w, err)
		return
	}
	out := struct {
		Transactions []transactionView `json:"transactions"`
		Next         string            `json:"next,omitempty"`
	}{[]transactionView{}, viewCursor(next)}
	for _, t := range found {
		out.Transactions = append(out.Transactions, viewTransaction(t))
	}
	reply(w, http.StatusOK, out)
}

// listTransactions takes the cursor "date/transaction" in the parameter after.
func (a *api) listTransactions(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	query := r.URL.Query()
	after, err := readCursor(query.Get("after"))
	if err != nil {
		a.fail(w, err)
		return
	}
	items, next, err := c.ledger.Transactions(r.Context(), scope, r.PathValue("account"), after, query.Get("deleted") == "true")
	if err != nil {
		a.fail(w, err)
		return
	}
	out := struct {
		Transactions []itemView `json:"transactions"`
		Next         string     `json:"next,omitempty"`
	}{Transactions: []itemView{}}
	for _, item := range items {
		view := itemView{viewTransaction(item.Transaction), item.Change.Decimal(), item.Balance.Decimal()}
		if item.Deleted {
			view.Balance = ""
		}
		out.Transactions = append(out.Transactions, view)
	}
	out.Next = viewCursor(next)
	reply(w, http.StatusOK, out)
}
