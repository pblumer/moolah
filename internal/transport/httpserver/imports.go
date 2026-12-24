package httpserver

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/pblumer/moolah/internal/importer"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

const (
	importPage      = 200
	maxChoicesBytes = 1 << 20
	// importTimeout is for reading a file after its upload, for booking it and
	// for undoing that. The largest files need more time than other requests.
	importTimeout = 2 * time.Minute
)

// unhurried extends the time for the answer. The context ends a little earlier,
// so that the person learns about it.
func unhurried(w http.ResponseWriter, r *http.Request) (context.Context, context.CancelFunc) {
	// Not every writer in tests has a deadline.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(importTimeout + 10*time.Second))
	return context.WithTimeout(r.Context(), importTimeout)
}

type importView struct {
	ID            string                 `json:"id"`
	AccountID     string                 `json:"account_id"`
	Format        string                 `json:"format"`
	Mapping       *importer.Profile      `json:"mapping,omitempty"`
	Part          int                    `json:"part"`
	AccountEnding string                 `json:"account_ending"`
	Statements    []ledger.StatementInfo `json:"statements"`
	State         ledger.ImportState     `json:"state"`
	CreatedBy     string                 `json:"created_by"`
	CreatedAt     time.Time              `json:"created_at"`
	BookedBy      string                 `json:"booked_by,omitempty"`
	BookedAt      *time.Time             `json:"booked_at,omitempty"`
	UndoneBy      string                 `json:"undone_by,omitempty"`
	UndoneAt      *time.Time             `json:"undone_at,omitempty"`
	RowCount      int                    `json:"row_count"`
	LineCount     int                    `json:"line_count"`    // rows with a transaction
	OriginalSize  int                    `json:"original_size"` // in bytes; 0 if the file is not kept
	OriginalUntil ledger.Date            `json:"original_until,omitempty"`
}

type importReviewView struct {
	importView
	// BookedAs is an import with the same file that counts already.
	BookedAs string                  `json:"booked_as,omitempty"`
	Review   string                  `json:"review,omitempty"` // only of drafts
	States   map[ledger.RowState]int `json:"states"`
	// Results counts every row once, by what booking does or did with it.
	Results map[string]int `json:"results"`
	// Suggested counts the rows whose category a person can accept.
	Suggested int `json:"suggested"`
}

type importRowView struct {
	Number           int               `json:"number"`
	Statement        int               `json:"statement"` // index in statements
	Position         int               `json:"position"`
	Detail           int               `json:"detail,omitempty"`
	Booked           string            `json:"booked"`
	Value            string            `json:"value,omitempty"`
	Amount           *moneyView        `json:"amount,omitempty"`
	Original         *moneyView        `json:"original,omitempty"`
	Text             string            `json:"text"`
	Counterparty     string            `json:"counterparty"`
	BankReference    string            `json:"bank_reference,omitempty"`
	PaymentReference string            `json:"payment_reference,omitempty"`
	Reversal         bool              `json:"reversal"`
	Problems         []importer.Code   `json:"problems"`
	Notes            []importer.Code   `json:"notes"`
	State            ledger.RowState   `json:"state"`
	Reason           ledger.Reason     `json:"reason,omitempty"`
	Match            *transactionView  `json:"match,omitempty"`
	Candidates       []transactionView `json:"candidates"`
	Counterparts     []counterpartView `json:"counterparts"`
	Action           ledger.Action     `json:"action"`                // empty: undecided
	CategoryID       string            `json:"category_id,omitempty"` // also that of a rule
	CategoryChosen   bool              `json:"category_chosen"`
	Suggestion       *suggestionView   `json:"suggestion,omitempty"`
	TransferID       string            `json:"transfer_account_id,omitempty"`
	ConnectID        string            `json:"connect_id,omitempty"`
	TransactionID    string            `json:"transaction_id,omitempty"`
	Released         bool              `json:"released"`
}

// counterpartView is without a transaction if the payment is only in a draft.
type counterpartView struct {
	AccountID   string           `json:"account_id"`
	Date        string           `json:"date"`
	Transaction *transactionView `json:"transaction,omitempty"`
}

type comparisonView struct {
	Bank       string `json:"bank"`
	Ledger     string `json:"ledger"`
	Difference string `json:"difference"`
}

type changeView struct {
	Transaction transactionView `json:"transaction"`
	Change      string          `json:"change"`
}

type openingView struct {
	Date     ledger.Date      `json:"date"`
	Amount   string           `json:"amount"`
	Replaces *transactionView `json:"replaces,omitempty"`
}

type reconciledView struct {
	From           ledger.Date      `json:"from"`
	To             ledger.Date      `json:"to"`
	Opening        *comparisonView  `json:"opening,omitempty"`
	Closing        *comparisonView  `json:"closing,omitempty"`
	SuggestOpening *openingView     `json:"suggested_opening,omitempty"`
	LaterOpening   *transactionView `json:"later_opening,omitempty"`
	Unconfirmed    []changeView     `json:"unconfirmed"`
	Changed        []changeView     `json:"changed"`
	LeftOut        int              `json:"left_out"` // rows
}

func viewImport(im ledger.Import) importView {
	v := importView{im.ID, im.AccountID, im.Format, im.Mapping, im.Part, im.AccountEnding, im.Statements, im.State, im.CreatedBy, im.CreatedAt,
		im.BookedBy, nil, im.UndoneBy, nil, im.RowCount, im.LineCount, im.OriginalSize, im.OriginalUntil}
	if !im.BookedAt.IsZero() {
		v.BookedAt = &im.BookedAt
	}
	if !im.UndoneAt.IsZero() {
		v.UndoneAt = &im.UndoneAt
	}
	return v
}

func (a *api) replyImport(w http.ResponseWriter, status int, r ledger.Review, err error) {
	if err != nil {
		a.fail(w, err)
		return
	}
	out := importReviewView{importView: viewImport(r.Import), BookedAs: r.BookedAs, Review: r.Token,
		States: map[ledger.RowState]int{}, Results: map[string]int{}}
	for _, row := range r.Rows {
		out.States[row.State]++
		out.Results[rowResult(row)]++
		if r.State == ledger.ImportDraft && row.Acceptable() {
			out.Suggested++
		}
	}
	reply(w, status, out)
}

// rowResult tells rows that a person left out from those that are not booked
// for another reason.
func rowResult(r ledger.ReviewedRow) string {
	switch {
	case r.Action == "":
		return "undecided"
	case r.Action == ledger.SkipRow && (r.State == ledger.RowPresent || r.State == ledger.RowFaulty):
		return string(r.State)
	}
	return string(r.Action)
}

func (a *api) listImports(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	imports, err := c.ledger.Imports(r.Context(), scope)
	if err != nil {
		a.fail(w, err)
		return
	}
	out := []importView{}
	for _, im := range imports {
		out = append(out, viewImport(im))
	}
	reply(w, http.StatusOK, out)
}

// upload waits until there is room for a file. Without room, done is nil.
func (a *api) upload(r *http.Request) (done func()) {
	select {
	case a.uploads <- struct{}{}:
		return func() { <-a.uploads }
	case <-r.Context().Done():
		return nil
	}
}

// previewColumns shows the first rows of a text file and keeps nothing.
func (a *api) previewColumns(w http.ResponseWriter, r *http.Request, _ caller, _ space.Scope) {
	done := a.upload(r)
	if done == nil {
		return
	}
	defer done()
	var in struct {
		File      []byte `json:"file"`
		Separator string `json:"separator"`
	}
	if !a.readUpTo(w, r, &in, maxUploadBytes) {
		return
	}
	separator, rows, err := importer.Preview(r.Context(), in.File, in.Separator)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, struct {
		Separator string          `json:"separator"`
		Rows      []importer.Line `json:"rows"`
	}{separator, rows})
}

// prepareImport takes the file inside of JSON, so that the checks of all other
// requests apply to it, too.
func (a *api) prepareImport(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	done := a.upload(r)
	if done == nil {
		return
	}
	defer done()
	var in struct {
		Operation string `json:"operation"`
		ledger.ImportInput
	}
	if !a.readUpTo(w, r, &in, maxUploadBytes) {
		return
	}
	ctx, cancel := unhurried(w, r)
	defer cancel()
	review, err := c.ledger.PrepareImport(ctx, scope, in.Operation, in.ImportInput)
	a.replyImport(w, http.StatusCreated, review, err)
}

func (a *api) getImport(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	review, err := c.ledger.Import(r.Context(), scope, r.PathValue("import"))
	a.replyImport(w, http.StatusOK, review, err)
}

// listImportRows takes the number of the last row in the parameter after, and
// optionally a state.
func (a *api) listImportRows(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	query := r.URL.Query()
	after := 0
	if text := query.Get("after"); text != "" {
		var err error
		if after, err = strconv.Atoi(text); err != nil {
			fail(w, http.StatusBadRequest, "invalid_request")
			return
		}
	}
	review, err := c.ledger.Import(r.Context(), scope, r.PathValue("import"))
	if err != nil {
		a.fail(w, err)
		return
	}
	out := struct {
		Review string          `json:"review,omitempty"`
		Rows   []importRowView `json:"rows"`
		Next   int             `json:"next,omitempty"`
	}{review.Token, []importRowView{}, 0}
	state := ledger.RowState(query.Get("state"))
	var page []ledger.ReviewedRow
	var ids []string
	for _, row := range review.Rows {
		if row.Number <= after || state != "" && row.State != state {
			continue
		}
		if len(page) == importPage {
			out.Next = page[len(page)-1].Number
			break
		}
		page = append(page, row)
		ids = append(ids, row.Candidates...)
		for _, o := range row.Counterparts {
			if o.TransactionID != "" {
				ids = append(ids, o.TransactionID)
			}
		}
		if row.Match != "" {
			ids = append(ids, row.Match)
		}
	}
	known, err := c.ledger.CurrentTransactions(r.Context(), scope, ids)
	if err != nil {
		a.fail(w, err)
		return
	}
	for _, row := range page {
		out.Rows = append(out.Rows, viewImportRow(row, known))
	}
	reply(w, http.StatusOK, out)
}

func viewImportRow(r ledger.ReviewedRow, known map[string]ledger.Transaction) importRowView {
	v := importRowView{Number: r.Number, Statement: r.Statement, Position: r.Position, Detail: r.Detail, Booked: r.Booked, Value: r.Value,
		Amount: viewMoney(r.Amount), Original: viewMoney(r.Original), Text: r.Text, Counterparty: r.Counterparty,
		BankReference: r.BankReference, PaymentReference: r.PaymentReference, Reversal: r.Reversal,
		Problems: append([]importer.Code{}, r.Problems...), Notes: append([]importer.Code{}, r.Notes...),
		State: r.State, Reason: r.Reason, Candidates: []transactionView{}, Counterparts: []counterpartView{}, Action: r.Action, CategoryID: r.Category(),
		CategoryChosen: r.Choice.CategoryChosen, Suggestion: viewSuggestion(r.Suggestion),
		TransactionID: r.TransactionID, Released: r.Released}
	if r.Action == ledger.ConnectRow {
		v.ConnectID = r.Choice.TransactionID
	}
	if r.Action == ledger.BookRow {
		v.TransferID = r.Choice.TransferAccountID
	}
	for _, o := range r.Counterparts {
		side := counterpartView{AccountID: o.AccountID, Date: o.Date}
		if t, ok := known[o.TransactionID]; ok {
			transaction := viewTransaction(t)
			side.Transaction = &transaction
		}
		v.Counterparts = append(v.Counterparts, side)
	}
	if t, ok := known[r.Match]; ok {
		match := viewTransaction(t)
		v.Match = &match
	}
	for _, id := range r.Candidates {
		if t, ok := known[id]; ok {
			v.Candidates = append(v.Candidates, viewTransaction(t))
		}
	}
	return v
}

// reconcileImport compares the balances of the file with the ledger.
func (a *api) reconcileImport(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	periods, err := c.ledger.Reconcile(r.Context(), scope, r.PathValue("import"))
	if err != nil {
		a.fail(w, err)
		return
	}
	var ids []string
	for _, p := range periods {
		for _, u := range append(slices.Clone(p.Unconfirmed), p.Changed...) {
			ids = append(ids, u.TransactionID)
		}
		if p.SuggestOpening != nil && p.SuggestOpening.Replaces != "" {
			ids = append(ids, p.SuggestOpening.Replaces)
		}
		if p.LaterOpening != "" {
			ids = append(ids, p.LaterOpening)
		}
	}
	known, err := c.ledger.CurrentTransactions(r.Context(), scope, ids)
	if err != nil {
		a.fail(w, err)
		return
	}
	compared := func(c *ledger.Comparison) *comparisonView {
		if c == nil {
			return nil
		}
		return &comparisonView{c.Bank.Decimal(), c.Ledger.Decimal(), c.Difference.Decimal()}
	}
	changes := func(all []ledger.Unconfirmed) []changeView {
		out := []changeView{}
		for _, u := range all {
			if t, ok := known[u.TransactionID]; ok {
				out = append(out, changeView{viewTransaction(t), u.Change.Decimal()})
			}
		}
		return out
	}
	out := []reconciledView{}
	for _, p := range periods {
		v := reconciledView{p.From, p.To, compared(p.Opening), compared(p.Closing), nil, nil, changes(p.Unconfirmed), changes(p.Changed), len(p.LeftOut)}
		if t, ok := known[p.LaterOpening]; ok {
			later := viewTransaction(t)
			v.LaterOpening = &later
		}
		if o := p.SuggestOpening; o != nil {
			v.SuggestOpening = &openingView{Date: o.Date, Amount: o.Amount.Decimal()}
			if t, ok := known[o.Replaces]; ok {
				replaces := viewTransaction(t)
				v.SuggestOpening.Replaces = &replaces
			}
		}
		out = append(out, v)
	}
	reply(w, http.StatusOK, out)
}

func (a *api) chooseImportRows(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Review string          `json:"review"`
		Rows   []ledger.Choice `json:"rows"`
	}
	if !a.readUpTo(w, r, &in, maxChoicesBytes) {
		return
	}
	review, err := c.ledger.ChooseRows(r.Context(), scope, r.PathValue("import"), in.Review, in.Rows)
	a.replyImport(w, http.StatusOK, review, err)
}

func (a *api) discardImport(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Review string `json:"review"`
	}
	if !a.read(w, r, &in) {
		return
	}
	if err := c.ledger.DiscardImport(r.Context(), scope, r.PathValue("import"), in.Review); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) bookImport(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
		Review    string `json:"review"`
	}
	if !a.read(w, r, &in) {
		return
	}
	ctx, cancel := unhurried(w, r)
	defer cancel()
	review, err := c.ledger.BookImport(ctx, scope, in.Operation, r.PathValue("import"), in.Review, c.person.Locale)
	a.replyImport(w, http.StatusOK, review, err)
}

func (a *api) undoImport(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	var in struct {
		Operation string `json:"operation"`
	}
	if !a.read(w, r, &in) {
		return
	}
	ctx, cancel := unhurried(w, r)
	defer cancel()
	review, err := c.ledger.UndoImport(ctx, scope, in.Operation, r.PathValue("import"))
	a.replyImport(w, http.StatusOK, review, err)
}

// getOriginal returns the file for download only. It is not trusted, so a
// browser must never show it as a page of this program.
func (a *api) getOriginal(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	content, format, err := c.ledger.Original(r.Context(), scope, r.PathValue("import"))
	if err != nil {
		a.fail(w, err)
		return
	}
	name := "statement.csv"
	switch format {
	case "camt.053":
		name = "statement.xml"
	case "pdf":
		name = "statement.pdf"
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("Content-Length", strconv.Itoa(len(content)))
	_, _ = w.Write(content)
}

func (a *api) deleteOriginal(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	if !a.read(w, r, &struct{}{}) {
		return
	}
	if err := c.ledger.DeleteOriginal(r.Context(), scope, r.PathValue("import")); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) deleteOriginals(w http.ResponseWriter, r *http.Request, c caller, scope space.Scope) {
	if !a.read(w, r, &struct{}{}) {
		return
	}
	if err := c.ledger.DeleteOriginals(r.Context(), scope); err != nil {
		a.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
