package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/importer"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/pdftext"
	"github.com/pblumer/moolah/internal/space"
)

// Statements are imported as a draft, reviewed and then booked in one step
// (ADR-0011). What a bank wrote is untrusted and must not get into errors.

var (
	ErrImport       = errors.New("no such import")
	ErrImportState  = errors.New("not possible in this state of the import")
	ErrMapping      = errors.New("a text file needs a column mapping, and other files have none")
	ErrStatementFor = errors.New("the statement has another currency than the account")
	ErrPart         = errors.New("the file has no such account")
	ErrChoice       = errors.New("this choice is not possible for the row")
	ErrUndecided    = errors.New("some rows still need a decision")
)

// PartsError lists the accounts of a file from which a person has to choose.
type PartsError struct{ Parts []FilePart }

func (PartsError) Error() string { return "the file has several accounts" }

// FilePart is one account in a file.
type FilePart struct {
	Part          int    `json:"part"`
	AccountEnding string `json:"account_ending"`
	Currency      string `json:"currency"`
	Rows          int    `json:"rows"`
}

// UndoError names the transactions that were changed after the import.
type UndoError struct{ TransactionIDs []string }

func (UndoError) Error() string {
	return "some transactions of the import were corrected, refunded or connected since"
}

// ImportState says whether an import counts.
type ImportState string

const (
	ImportDraft  ImportState = "draft"
	ImportBooked ImportState = "booked"
	ImportUndone ImportState = "undone"
)

// Import has the rows of a file for one account.
type Import struct {
	ID        string
	AccountID string
	Format    string // camt.053, csv or pdf
	// Source is equal for files that write the same text for the same payment.
	Source           string
	Mapping          *importer.Profile // of a CSV file, with everything taken from the file
	Fingerprint      [sha256.Size]byte // of the file
	Part             int               // number of the account in the file
	UniqueReferences bool              // the bank never gives a reference twice
	AccountEnding    string
	Statements       []StatementInfo
	State            ImportState
	Version          int64 // counts the changes of a draft
	CreatedBy        string
	CreatedAt        time.Time
	BookedBy         string
	BookedAt         time.Time
	UndoneBy         string
	UndoneAt         time.Time
	RowCount         int // when read in a list
	LineCount        int
	OriginalSize     int // in bytes; 0 if the file is not kept
	// OriginalUntil is the day on which a kept file is deleted, or empty.
	OriginalUntil Date
}

// StatementInfo is what a file says about a period. Amounts are decimal
// numbers in the currency of the account.
type StatementInfo struct {
	From     string          `json:"from,omitempty"`
	To       string          `json:"to,omitempty"`
	Opening  *BalanceInfo    `json:"opening,omitempty"`
	Closing  *BalanceInfo    `json:"closing,omitempty"`
	Ignored  []int           `json:"ignored,omitempty"` // lines of a text file
	Problems []importer.Code `json:"problems,omitempty"`
}

// BalanceInfo is a balance that the bank states.
type BalanceInfo struct {
	Date   string `json:"date,omitempty"`
	Amount string `json:"amount"`
}

// Action is what booking does with a row.
type Action string

const (
	BookRow    Action = "book"
	SkipRow    Action = "skip"
	ConnectRow Action = "connect" // to a transaction that exists
)

// Choice is what a person decided about a row. An empty action returns to the
// suggestion.
type Choice struct {
	Number        int    `json:"number"`
	Action        Action `json:"action"`
	CategoryID    string `json:"category_id"`
	TransactionID string `json:"transaction_id"` // to connect
	// TransferAccountID is another own account. The row is then booked as a
	// transfer and has no category.
	TransferAccountID string `json:"transfer_account_id"`
	// CategoryChosen: a person decided about the category, also that there is
	// none. Otherwise a rule can set it.
	CategoryChosen bool `json:"category_chosen"`
	// For is the situation in which the action was chosen. In another one, for
	// example when the payment has been booked meanwhile, it does not count.
	For string `json:"-"`
}

// StatementRow is a stored row.
type StatementRow struct {
	Number    int // in the import, from 1
	Statement int // index in Import.Statements
	importer.Row
	Choice Choice

	// The result of booking.
	State         RowState
	TransactionID string
	Created       bool // by this import
	Released      bool
}

// Line is an earlier row for the same account that has a transaction.
type Line struct {
	TransactionID string
	Booked        string
	Amount        money.Amount
	Texts         [3]string
	Reference     string // only if it is unique
	Source        string
}

func (r StatementRow) texts() [3]string { return [3]string{r.Text, r.Counterparty, r.PaymentReference} }

// Unconfirmed is a transaction that no statement of the account has shown yet.
type Unconfirmed struct {
	TransactionID string
	Date          Date
	Change        money.Amount // of the balance of the account
}

// Counterpart may be the other side of a payment between own accounts: either a
// transaction that was recorded as an expense or income of the other account,
// or a row of another draft.
type Counterpart struct {
	AccountID     string
	TransactionID string
	EntryID       string // its current version
	Date          string
	Change        money.Amount // of the balance of the other account
	Reference     string       // of the payment
}

// ImportContent is an import with everything it is compared with. The last
// seven are only read for drafts.
type ImportContent struct {
	Import
	Rows        []StatementRow
	Lines       []Line        // same day or reference as a row
	Unconfirmed []Unconfirmed // same amount as a row and at most NearDays apart
	// Counterparts have the opposite amount and are at most NearDays apart.
	Counterparts []Counterpart
	BookedAs     string // ID of the booked import of the same file
	Accounts     []Account
	Rules        []Rule
	Frequencies  []Frequency
}

// NearDays is how far a transaction entered by hand can be from the row.
const NearDays = 5

const maxCandidatesOfRow = 5

// RowState says what is known about a row.
type RowState string

const (
	RowNew       RowState = "new"
	RowPresent   RowState = "present"   // already there
	RowUncertain RowState = "uncertain" // a person must decide
	RowFaulty    RowState = "faulty"    // cannot be booked
)

// Reason explains a state.
type Reason string

const (
	SameReference     Reason = "same_reference"
	SameText          Reason = "same_text"
	ReferenceDiffers  Reason = "reference_amount_differs" // known reference, other amount
	ReferenceRepeated Reason = "reference_repeated"       // more often than before
	OtherReference    Reason = "other_reference"          // equal except for the reference
	OtherSource       Reason = "other_source"             // same day and amount in a file that writes other texts
	MaybeRecorded     Reason = "maybe_recorded"           // a transaction without a line fits
	OtherAccount      Reason = "other_account"            // an expense or income of another own account has the opposite amount
	OtherDraft        Reason = "other_draft"              // the same, but only in a draft
)

// ReviewedRow is a row with its state and what booking will do.
type ReviewedRow struct {
	StatementRow
	Reason Reason
	// Match is the transaction of the line that the row was compared with.
	Match      string
	Candidates []string // transactions to connect, the closest day first
	// Counterparts are ordered by how well they fit. A row can be connected to
	// those with a transaction, too, which then becomes a transfer.
	Counterparts []Counterpart
	Suggestion   *Suggestion
	Action       Action // empty: a person must decide
}

// counterpart returns the one with this transaction, or nil.
func (r ReviewedRow) counterpart(transactionID string) *Counterpart {
	for i, c := range r.Counterparts {
		if c.TransactionID == transactionID && transactionID != "" {
			return &r.Counterparts[i]
		}
	}
	return nil
}

// situation is what a choice refers to.
func (r ReviewedRow) situation() string {
	return strings.Join([]string{string(r.State), string(r.Reason), r.Match}, "/")
}

// Review is an import with the current state of its rows.
type Review struct {
	Import
	BookedAs string
	Rows     []ReviewedRow
	// Token changes with everything that a person sees in a review.
	Token string
	// dates has the days of the transactions that rows can be connected to.
	dates map[string]Date
}

// ImportInput is a file for an account.
type ImportInput struct {
	AccountID string            `json:"account_id"`
	File      []byte            `json:"file"`
	Mapping   *importer.Profile `json:"mapping"` // only of text files
	// Part chooses an account if the file has several.
	Part int `json:"part"`
}

func (in ImportInput) read(ctx context.Context) (format string, parts [][]importer.Statement, p *importer.Profile, err error) {
	switch importer.Detect(in.File) {
	case importer.KindXML:
		if in.Mapping != nil {
			return "", nil, nil, ErrMapping
		}
		statements, err := importer.ParseCAMT(ctx, in.File)
		if err != nil {
			return "", nil, nil, err
		}
		for _, s := range statements {
			if s.Account > len(parts) {
				parts = append(parts, nil)
			}
			parts[s.Account-1] = append(parts[s.Account-1], s)
		}
		return "camt.053", parts, nil, nil
	case importer.KindText:
		if in.Mapping == nil {
			return "", nil, nil, ErrMapping
		}
		s, profile, err := importer.ParseCSV(ctx, in.File, *in.Mapping)
		return "csv", [][]importer.Statement{{s}}, &profile, err
	case importer.KindPDF:
		if in.Mapping != nil {
			return "", nil, nil, ErrMapping
		}
		document, err := pdftext.Read(ctx, in.File)
		if err != nil {
			return "", nil, nil, err
		}
		s, err := importer.ParsePDF(document)
		return "pdf", [][]importer.Statement{{s}}, nil, err
	}
	return "", nil, nil, importer.ErrFormat
}

// PrepareImport reads a file and stores its rows as a draft.
func (s *Service) PrepareImport(ctx context.Context, scope space.Scope, operation string, in ImportInput) (Review, error) {
	if !scope.Can(space.Prepare) {
		return Review{}, space.ErrForbidden
	}
	if len(in.File) > importer.MaxBytes {
		return Review{}, importer.ErrTooLarge
	}
	fingerprint := sha256.Sum256(in.File)
	op, err := NewOperation(scope, operation, "import.prepare", []any{in.AccountID, fingerprint, in.Mapping, in.Part})
	if err != nil {
		return Review{}, err
	}
	account, err := s.store.Account(ctx, scope, in.AccountID)
	if err != nil {
		return Review{}, err
	}
	if !account.holdsMoney() {
		return Review{}, ErrAccount
	}
	if account.Closed {
		return Review{}, ErrClosed
	}
	format, parts, profile, err := in.read(ctx)
	if err != nil {
		return Review{}, err
	}
	if in.Part == 0 {
		if len(parts) > 1 {
			return Review{}, describeParts(parts)
		}
		in.Part = 1
	}
	if in.Part < 0 || in.Part > len(parts) {
		return Review{}, ErrPart
	}
	im := Import{ID: uuid.NewV7().String(), AccountID: account.ID, Format: format, Source: format, Mapping: profile,
		Fingerprint: fingerprint, Part: in.Part, UniqueReferences: true, State: ImportDraft, Version: 1,
		CreatedBy: scope.PersonID(), CreatedAt: s.now()}
	if format == "pdf" {
		im.Source = format + ":" + importer.CumulusLayout
	}
	if profile != nil {
		im.Source, im.UniqueReferences = format+":"+profile.TextSource(), profile.UniqueReferences
	}
	var rows []StatementRow
	for i, statement := range parts[in.Part-1] {
		if statement.Currency != "" && statement.Currency != account.Currency {
			return Review{}, ErrStatementFor
		}
		im.AccountEnding = statement.AccountEnding
		im.Statements = append(im.Statements, describeStatement(statement, account.Currency))
		for _, row := range statement.Rows {
			rows = append(rows, StatementRow{Number: len(rows) + 1, Statement: i, Row: checkRow(row, account.Currency)})
		}
	}
	if len(rows) == 0 {
		return Review{}, importer.ErrEmpty
	}
	id, err := s.store.CreateImport(ctx, scope, op, im, rows, in.File)
	if err != nil {
		return Review{}, err
	}
	return s.Import(ctx, scope, id)
}

func describeParts(parts [][]importer.Statement) PartsError {
	var out PartsError
	for i, statements := range parts {
		p := FilePart{Part: i + 1, AccountEnding: statements[0].AccountEnding, Currency: statements[0].Currency}
		for _, s := range statements {
			p.Rows += len(s.Rows)
		}
		out.Parts = append(out.Parts, p)
	}
	return out
}

func describeStatement(s importer.Statement, currency string) StatementInfo {
	info := StatementInfo{From: s.From, To: s.To, Ignored: s.Ignored, Problems: slices.Clone(s.Problems)}
	for _, b := range []struct {
		from *importer.Balance
		to   **BalanceInfo
	}{{s.Opening, &info.Opening}, {s.Closing, &info.Closing}} {
		switch {
		case b.from == nil:
		case b.from.Amount.Currency() == currency:
			*b.to = &BalanceInfo{b.from.Date, b.from.Amount.Decimal()}
		case !slices.Contains(info.Problems, importer.BadBalance):
			info.Problems = append(info.Problems, importer.BadBalance)
		}
	}
	return info
}

// checkRow adds the problems that depend on the account and the ledger.
func checkRow(r importer.Row, currency string) importer.Row {
	problem := func(c importer.Code) {
		if !slices.Contains(r.Problems, c) {
			r.Problems = append(slices.Clone(r.Problems), c)
		}
	}
	if c := r.Amount.Currency(); c != "" && c != currency {
		problem(importer.OtherCurrency)
	}
	if m := r.Amount.Minor(); m > MaxMinor || m < -MaxMinor {
		problem(importer.BadAmount)
	}
	return r
}

// Imports lists all imports of the space, newest first.
func (s *Service) Imports(ctx context.Context, scope space.Scope) ([]Import, error) {
	return s.store.Imports(ctx, scope)
}

// Import returns an import with the current state of its rows.
func (s *Service) Import(ctx context.Context, scope space.Scope, id string) (Review, error) {
	content, err := s.store.ImportContent(ctx, scope, id)
	if err != nil {
		return Review{}, err
	}
	return content.review(), nil
}

// CurrentTransactions returns the last versions of transactions by their ID.
func (s *Service) CurrentTransactions(ctx context.Context, scope space.Scope, ids []string) (map[string]Transaction, error) {
	entries, err := s.store.LastEntries(ctx, scope, ids)
	if err != nil {
		return nil, err
	}
	out := map[string]Transaction{}
	for _, e := range entries {
		t := e.view()
		t.Deleted = e.ReversedBy != ""
		out[t.ID] = t
	}
	return out, nil
}

// review compares the rows with what is in the ledger. It only looks at its
// input, so that booking can repeat it inside of the transaction.
func (c ImportContent) review() Review {
	out := Review{Import: c.Import, BookedAs: c.BookedAs, dates: map[string]Date{}}
	for _, u := range c.Unconfirmed {
		out.dates[u.TransactionID] = u.Date
	}
	for _, r := range c.Rows {
		out.Rows = append(out.Rows, ReviewedRow{StatementRow: r})
	}
	if c.State != ImportDraft {
		for i := range out.Rows {
			switch r := &out.Rows[i]; {
			case r.TransactionID == "":
				r.Action = SkipRow
			case r.Created:
				r.Action = BookRow
			default:
				r.Action = ConnectRow
			}
		}
		return out
	}
	c.compare(out.Rows)
	connected := map[string]bool{}
	suggester := newSuggester(c.Rules, c.Frequencies, c.Accounts)
	for i := range out.Rows {
		r := &out.Rows[i]
		r.decide(connected)
		if r.State == RowNew || r.State == RowUncertain {
			r.Suggestion = suggester.suggest(payment{c.AccountID, r.Amount, r.Counterparty, []string{r.Text, r.PaymentReference}})
		}
	}
	out.Token = out.token()
	return out
}

type dayAmount struct {
	day    string
	amount money.Amount
}

func (c ImportContent) compare(rows []ReviewedRow) {
	byReference, byDay := map[string][]int{}, map[dayAmount][]int{}
	for i, l := range c.Lines {
		if l.Reference != "" {
			byReference[l.Reference] = append(byReference[l.Reference], i)
		}
		key := dayAmount{l.Booked, l.Amount}
		byDay[key] = append(byDay[key], i)
	}
	used := make([]bool, len(c.Lines)) // a line explains one row
	match := func(r *ReviewedRow, lines []int, state RowState, reason Reason, fits func(Line) bool) bool {
		for _, i := range lines {
			if !used[i] && fits(c.Lines[i]) {
				used[i] = true
				r.State, r.Reason, r.Match = state, reason, c.Lines[i].TransactionID
				return true
			}
		}
		return false
	}
	reference := func(r *ReviewedRow) string {
		if !c.UniqueReferences {
			return ""
		}
		return r.BankReference
	}
	for i := range rows {
		if len(rows[i].Problems) > 0 {
			rows[i].State = RowFaulty
		}
	}

	// Equal references of the whole file come first, so that no weaker
	// similarity takes their lines.
	for i := range rows {
		if r := &rows[i]; r.State == "" && reference(r) != "" {
			match(r, byReference[reference(r)], RowPresent, SameReference, func(l Line) bool { return l.Amount == r.Amount })
		}
	}
	inFile := map[string]bool{}
	for i := range rows {
		r := &rows[i]
		ref := reference(r)
		if r.State == RowFaulty || ref == "" {
			continue
		}
		lines := byReference[ref]
		switch {
		case r.State != "":
		case len(lines) > 0:
			r.State, r.Reason, r.Match = RowUncertain, ReferenceDiffers, c.Lines[lines[0]].TransactionID
			for _, l := range lines {
				if c.Lines[l].Amount == r.Amount {
					r.Reason, r.Match = ReferenceRepeated, c.Lines[l].TransactionID
				}
			}
		case inFile[ref]:
			r.State, r.Reason = RowUncertain, ReferenceRepeated
		}
		inFile[ref] = true
	}

	for i := range rows {
		r := &rows[i]
		if r.State != "" {
			continue
		}
		lines := byDay[dayAmount{r.Booked, r.Amount}]
		equal := func(l Line) bool { return l.Source == c.Source && l.Texts == r.texts() }
		_ = match(r, lines, RowPresent, SameText, func(l Line) bool {
			return equal(l) && (l.Reference == "" || reference(r) == "")
		}) || match(r, lines, RowUncertain, OtherReference, equal)
	}
	for i := range rows {
		r := &rows[i]
		if r.State != "" {
			continue
		}
		// Nobody can tell which of several rows the line belongs to, so all of
		// them are uncertain.
		for _, l := range byDay[dayAmount{r.Booked, r.Amount}] {
			if !used[l] && c.Lines[l].Source != c.Source {
				r.State, r.Reason, r.Match = RowUncertain, OtherSource, c.Lines[l].TransactionID
				break
			}
		}
	}

	byAmount := map[money.Amount][]Unconfirmed{}
	for _, u := range c.Unconfirmed {
		byAmount[u.Change] = append(byAmount[u.Change], u)
	}
	for i := range rows {
		r := &rows[i]
		if r.State == RowPresent || r.State == RowFaulty {
			continue
		}
		near := []Unconfirmed{}
		for _, u := range byAmount[r.Amount] {
			if daysApart(string(u.Date), r.Booked) <= NearDays {
				near = append(near, u)
			}
		}
		slices.SortStableFunc(near, func(a, b Unconfirmed) int {
			return daysApart(string(a.Date), r.Booked) - daysApart(string(b.Date), r.Booked)
		})
		for _, u := range near[:min(len(near), maxCandidatesOfRow)] {
			r.Candidates = append(r.Candidates, u.TransactionID)
		}
		r.Counterparts = c.counterparts(r.StatementRow)
		switch {
		case r.State != "":
		case len(near) > 0:
			r.State, r.Reason = RowUncertain, MaybeRecorded
		case len(r.Counterparts) > 0:
			r.State, r.Reason = RowUncertain, OtherDraft
			if slices.ContainsFunc(r.Counterparts, func(o Counterpart) bool { return o.TransactionID != "" }) {
				r.Reason = OtherAccount
			}
		default:
			r.State = RowNew
		}
	}
}

// counterparts returns those that fit: an equal reference first, then the
// closest day.
func (c ImportContent) counterparts(r StatementRow) []Counterpart {
	var out []Counterpart
	for _, other := range c.Counterparts {
		if other.Change == r.Amount.Neg() && daysApart(other.Date, r.Booked) <= NearDays {
			out = append(out, other)
		}
	}
	rank := func(o Counterpart) int {
		days := daysApart(o.Date, r.Booked)
		if o.Reference == "" || o.Reference != r.PaymentReference {
			days += 2 * NearDays
		}
		return days
	}
	slices.SortStableFunc(out, func(a, b Counterpart) int { return rank(a) - rank(b) })
	return out[:min(len(out), maxCandidatesOfRow)]
}

func daysApart(a, b string) int {
	from, err1 := time.Parse(time.DateOnly, a)
	to, err2 := time.Parse(time.DateOnly, b)
	if err1 != nil || err2 != nil {
		return 1 << 30
	}
	return int(to.Sub(from).Abs().Hours() / 24)
}

// decide sets what booking does. connected has the transactions that earlier
// rows take, because each can have one line only.
func (r *ReviewedRow) decide(connected map[string]bool) {
	if r.State == RowFaulty {
		r.Action = SkipRow
		return
	}
	if r.Choice.Action != "" && r.Choice.For == r.situation() {
		if r.Choice.Action != ConnectRow {
			r.Action = r.Choice.Action
			return
		}
		if id := r.Choice.TransactionID; (slices.Contains(r.Candidates, id) || r.counterpart(id) != nil) && !connected[id] {
			r.Action, connected[id] = ConnectRow, true
		}
		return
	}
	switch r.State {
	case RowNew:
		// Somebody decided something else when there was a doubt. Booking it
		// as an expense now could be wrong, so ask again.
		if r.Choice.Action != "" {
			return
		}
		r.Action = BookRow
	case RowPresent:
		r.Action = SkipRow
	}
}

func (r Review) token() string {
	h := sha256.New()
	e := json.NewEncoder(h)
	_ = e.Encode([]any{r.ID, r.Version, r.BookedAs}) // a hash cannot fail
	for _, row := range r.Rows {
		_ = e.Encode([]any{row.Number, row.situation(), row.Candidates, row.Action, row.Choice.CategoryID, row.Choice.TransactionID,
			row.Choice.TransferAccountID, row.Choice.CategoryChosen})
		if s := row.Suggestion; s != nil {
			_ = e.Encode([]any{s.RuleID, s.CategoryID, s.ByRule, s.Counterparty, s.Tags})
		}
		for _, c := range row.Counterparts {
			_ = e.Encode([]any{c.AccountID, c.TransactionID, c.EntryID, c.Date})
		}
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// draft returns the review of a draft. token is that of the review that the
// person saw; if anything changed since, the result is ErrConflict.
func (s *Service) draft(ctx context.Context, scope space.Scope, id, token string) (Review, error) {
	review, err := s.Import(ctx, scope, id)
	switch {
	case err != nil:
		return Review{}, err
	case review.State != ImportDraft:
		return Review{}, ErrImportState
	case review.Token != token:
		return Review{}, ErrConflict
	}
	return review, nil
}

// ChooseRows stores decisions about rows of a draft; see draft for token.
func (s *Service) ChooseRows(ctx context.Context, scope space.Scope, id, token string, choices []Choice) (Review, error) {
	if !scope.Can(space.Prepare) {
		return Review{}, space.ErrForbidden
	}
	review, err := s.draft(ctx, scope, id, token)
	if err != nil {
		return Review{}, err
	}
	accounts, err := s.store.Accounts(ctx, scope)
	if err != nil {
		return Review{}, err
	}
	categories, own, currencies := map[string]Type{}, map[string]bool{}, map[string]string{}
	for _, a := range accounts {
		currencies[a.ID] = a.Currency
		own[a.ID] = a.holdsMoney() && !a.Closed && a.ID != review.AccountID
		if a.Kind == Category {
			categories[a.ID] = a.Type
		}
	}
	checked, seen := []Choice{}, map[int]bool{}
	for _, c := range choices {
		if c.Number < 1 || c.Number > len(review.Rows) || seen[c.Number] {
			return Review{}, ErrChoice
		}
		seen[c.Number] = true
		row := review.Rows[c.Number-1]
		to := c.TransferAccountID
		kind := Expense
		if row.Amount.Sign() > 0 {
			kind = Income
		}
		if c.CategoryID != "" {
			c.CategoryChosen = true
		}
		_, known := categories[c.CategoryID]
		switch {
		case c.CategoryID != "" && !known:
			return Review{}, ErrAccount
		case to != "" && (c.Action != BookRow || c.CategoryID != "" || !own[to] || currencies[to] != row.Amount.Currency()),
			row.State == RowFaulty && c.Action != "" && c.Action != SkipRow,
			row.State == RowFaulty && c.CategoryID != "",
			c.CategoryID != "" && categories[c.CategoryID] != kind,
			!slices.Contains([]Action{"", BookRow, SkipRow, ConnectRow}, c.Action),
			(c.Action == ConnectRow) != (c.TransactionID != ""),
			c.Action == ConnectRow && !slices.Contains(row.Candidates, c.TransactionID) && row.counterpart(c.TransactionID) == nil:
			return Review{}, ErrChoice
		}
		if c.Action != "" {
			c.For = row.situation()
		}
		checked = append(checked, c)
	}
	if err := s.store.SaveChoices(ctx, scope, id, review.Version, checked); err != nil {
		return Review{}, err
	}
	return s.Import(ctx, scope, id)
}

// DiscardImport deletes a draft with its rows; see draft for token.
func (s *Service) DiscardImport(ctx context.Context, scope space.Scope, id, token string) error {
	if !scope.Can(space.Prepare) {
		return space.ErrForbidden
	}
	review, err := s.draft(ctx, scope, id, token)
	if err != nil {
		return err
	}
	return s.store.DeleteImport(ctx, scope, id, review.Version)
}

// Booking is what an import adds.
type Booking struct {
	Categories []Account
	Rows       []BookedRow // all of them, in order
}

// BookedRow has an entry or a transaction to connect, or neither.
type BookedRow struct {
	State         RowState
	Entry         *Entry
	TransactionID string
	// Merge turns the current version of the transaction into a transfer. It
	// returns the reversal and the new version.
	Merge func(Entry) (reversal, transfer Entry)
}

var uncategorized = map[string]string{"en": "Not categorized", "de": "Nicht kategorisiert"}

// BookImport records all chosen rows or none; see draft for token. The locale is
// only for the names of new categories.
func (s *Service) BookImport(ctx context.Context, scope space.Scope, operation, id, token, locale string) (Review, error) {
	if !scope.CanAsPerson(space.Post) {
		return Review{}, space.ErrForbidden
	}
	op, err := NewOperation(scope, operation, "import.book", []string{id, token})
	if err != nil {
		return Review{}, err
	}
	err = s.store.BookImport(ctx, scope, op, id, func(c ImportContent, accounts []Account) (Booking, error) {
		if c.State != ImportDraft {
			return Booking{}, ErrImportState
		}
		review := c.review()
		if review.Token != token {
			return Booking{}, ErrConflict
		}
		return s.booking(scope, review, accounts, locale)
	})
	if err != nil {
		return Review{}, err
	}
	return s.Import(ctx, scope, id)
}

func (s *Service) booking(scope space.Scope, review Review, accounts []Account, locale string) (Booking, error) {
	var out Booking
	collect := map[Type]string{}
	for _, a := range accounts {
		if a.Uncategorized {
			collect[a.Type] = a.ID
		}
	}
	for _, r := range review.Rows {
		booked := BookedRow{State: r.State}
		switch r.Action {
		case "":
			return Booking{}, ErrUndecided
		case ConnectRow:
			booked.TransactionID = r.Choice.TransactionID
			if r.counterpart(booked.TransactionID) != nil {
				booked.Merge = func(old Entry) (Entry, Entry) {
					// It keeps its day: that is what the other account shows.
					e := transfer(review.AccountID, old.Postings[0].AccountID, r.Amount)
					e.Date, e.TransactionID = old.Date, old.TransactionID
					return s.stamp(scope, old.opposite()), s.stamp(scope, e)
				}
			}
		case BookRow:
			kind, t := Spending, Expense
			if r.Amount.Sign() > 0 {
				kind, t = Earning, Income
			}
			category := r.Category()
			if r.Choice.TransferAccountID != "" {
				kind, category = Transfer, r.Choice.TransferAccountID
			}
			if category == "" {
				if category = collect[t]; category == "" {
					name, ok := uncategorized[locale]
					if !ok {
						name = uncategorized["en"]
					}
					a := Account{ID: uuid.NewV7().String(), Kind: Category, Type: t, Details: Details{Name: name}, Version: 1, Uncategorized: true}
					out.Categories = append(out.Categories, a)
					category, collect[t] = a.ID, a.ID
				}
			}
			var labels LabelInput
			if r.Suggestion != nil && kind != Transfer {
				labels.Counterparty, labels.Tags = r.Suggestion.Counterparty, r.Suggestion.Tags
			}
			e, err := bookedEntry(r.StatementRow, review.AccountID, kind, category, labels)
			if err != nil {
				return Booking{}, fmt.Errorf("row %d: %w", r.Number, err)
			}
			e = s.stamp(scope, e)
			booked.Entry, booked.TransactionID = &e, e.ID
		}
		out.Rows = append(out.Rows, booked)
	}
	return out, nil
}

// transfer has the account that money leaves first. change is that of the own
// account.
func transfer(own, other string, change money.Amount) Entry {
	postings := []Posting{{own, change}, {other, change.Neg()}}
	if change.Sign() > 0 {
		slices.Reverse(postings)
	}
	return Entry{Kind: Transfer, Draft: Draft{Postings: postings}}
}

// bookedEntry turns a row into an expense, an income or a transfer; other is
// the category or the other account. The text goes into the note, so that it
// can be found; the row keeps it in any case. A rule can set the counterparty
// and tags.
func bookedEntry(r StatementRow, accountID string, kind EntryKind, other string, labels LabelInput) (Entry, error) {
	e := Entry{Kind: kind, Draft: Draft{Postings: []Posting{{accountID, r.Amount}, {other, r.Amount.Neg()}}}}
	if kind == Transfer {
		e = transfer(accountID, other, r.Amount)
	}
	e.Date = Date(r.Booked)
	if o := r.Original; kind != Transfer && o.Currency() != "" && o.Currency() != r.Amount.Currency() {
		if o.Sign() < 0 {
			o = o.Neg()
		}
		if o.Sign() > 0 && o.Minor() <= MaxMinor {
			e.Original = o
		}
	}
	labels.Note = r.Text
	if labels.Counterparty == "" {
		labels.Counterparty = shortened(r.Counterparty)
	}
	var err error
	e.Labels, err = labels.labels()
	if err != nil {
		return Entry{}, err
	}
	if !e.Labels.empty() {
		e.Labels.Revision = 1
	}
	return e, e.validate()
}

// UndoImport reverses the transactions of an import and releases its lines.
// Transactions that existed before stay; those that the import turned into
// transfers are again what they were. If one was changed since, nothing
// happens and the result is an UndoError.
func (s *Service) UndoImport(ctx context.Context, scope space.Scope, operation, id string) (Review, error) {
	if !scope.CanAsPerson(space.Post) {
		return Review{}, space.ErrForbidden
	}
	op, err := NewOperation(scope, operation, "import.undo", id)
	if err != nil {
		return Review{}, err
	}
	err = s.store.UndoImport(ctx, scope, op, id, func(e Entry) Entry { return s.stamp(scope, e.opposite()) }, func(e Entry) Entry {
		return s.stamp(scope, Entry{Kind: e.Kind, TransactionID: e.TransactionID, Draft: e.Draft})
	})
	if err != nil {
		return Review{}, err
	}
	return s.Import(ctx, scope, id)
}
