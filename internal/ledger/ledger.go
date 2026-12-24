// Package ledger records balanced, unchangeable journal entries. Amounts are
// signed: debit is positive, credit is negative. See ADR-0002 and ADR-0010.
package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/space"
)

const (
	// MaxMinor keeps sums far away from the limits of int64: ten trillion
	// francs per posting.
	MaxMinor    = 1_000_000_000_000_000
	maxPostings = 500
)

var (
	ErrNotFound    = errors.New("no such entry")
	ErrOperation   = errors.New("the operation ID is missing or was used for something else")
	ErrDate        = errors.New("not a calendar date such as 2026-12-31")
	ErrPostings    = errors.New("an entry needs 2 to 500 postings with amounts that are not zero or too large")
	ErrUnbalanced  = errors.New("the postings do not add up to zero in every currency")
	ErrAccount     = errors.New("no such account, or it has another currency")
	ErrClosed      = errors.New("the account or category is closed")
	ErrNotEmpty    = errors.New("the account still has a balance")
	ErrDetails     = errors.New("the account needs a valid kind, name and reference")
	ErrParent      = errors.New("this category cannot have such a subcategory")
	ErrConflict    = errors.New("the account was changed meanwhile")
	ErrTransaction = errors.New("the fields do not fit the kind of transaction")
	ErrDiffers     = errors.New("the amounts or dates of the two movements differ")
	ErrRefund      = errors.New("more is refunded than was spent in a category")
	ErrOpening     = errors.New("the account already has an opening balance")
	ErrRateExists  = errors.New("there is already a rate for this day")
	ErrNoRate      = errors.New("no such rate")
	ErrRate        = errors.New("a rate needs a day, two currencies, a positive number and a source")
	ErrTooLarge    = errors.New("an amount is too large after converting it")
	ErrReversed    = errors.New("the entry is already reversed or is itself a reversal")
)

// Type of an account.
type Type string

const (
	Asset     Type = "asset"
	Liability Type = "liability"
	Income    Type = "income"
	Expense   Type = "expense"
	Equity    Type = "equity"
)

// Date is a calendar day without time or zone, for example "2026-12-31".
type Date string

// ParseDate checks that the day exists.
func ParseDate(text string) (Date, error) {
	if t, err := time.Parse(time.DateOnly, text); err != nil || t.Year() < 1900 {
		return "", ErrDate
	}
	return Date(text), nil
}

// Posting adds an amount to an account.
type Posting struct {
	AccountID string
	Amount    money.Amount
}

// Draft is an entry before it is recorded.
type Draft struct {
	Date     Date
	Postings []Posting
}

func (d Draft) validate() error {
	if _, err := ParseDate(string(d.Date)); err != nil {
		return err
	}
	if len(d.Postings) < 2 || len(d.Postings) > maxPostings {
		return ErrPostings
	}
	sums := map[string]money.Amount{}
	for _, p := range d.Postings {
		if m := p.Amount.Minor(); m == 0 || m > MaxMinor || m < -MaxMinor {
			return ErrPostings
		}
		sum, ok := sums[p.Amount.Currency()]
		if !ok {
			sums[p.Amount.Currency()] = p.Amount
			continue
		}
		sum, err := sum.Add(p.Amount)
		if err != nil {
			return err
		}
		sums[p.Amount.Currency()] = sum
	}
	for _, sum := range sums {
		if sum.Sign() != 0 {
			return ErrUnbalanced
		}
	}
	return nil
}

// Entry is a recorded draft.
type Entry struct {
	ID            string
	TransactionID string // ID of the first version
	Kind          EntryKind
	Refunds       string // transaction of the expense, for refunds
	Draft
	Original   money.Amount // paid abroad, for information; usually none
	Link       LinkState    // of current movements, when read
	Labels     Labels       // of the transaction; only written with its first entry
	Reverses   string       // ID of the entry this one cancels, if any
	ReversedBy string       // ID of the entry that cancels this one, if any
	CreatedBy  string       // person
	Author     string       // login name of that person, when read
	CreatedAt  time.Time
}

// Operation identifies a command, so that repeating it has no further effect.
type Operation struct {
	ID string
	// Kind names the command, such as transaction.record.
	Kind string
	// Hash covers everything the command does.
	Hash [sha256.Size]byte
	// Agent and PerDay are set for a booking by an agent: the store counts it
	// in the same transaction and refuses it beyond PerDay a day.
	Agent  string
	PerDay int
	// Proposal is set when a person approves a proposal of Agent: the store
	// marks it approved in the same transaction, and the booking does not
	// count for the day of the agent.
	Proposal string
}

// NewOperation checks the ID. The input is everything the command does.
func NewOperation(scope space.Scope, id, kind string, input any) (Operation, error) {
	parsed, err := uuid.Parse(id)
	if err != nil || parsed.String() != id {
		return Operation{}, ErrOperation
	}
	who := []any{kind, scope.PersonID(), input}
	if scope.AgentID() != "" {
		who = append(who, scope.AgentID())
	}
	content, err := json.Marshal(who)
	if err != nil {
		return Operation{}, err
	}
	return Operation{ID: id, Kind: kind, Hash: sha256.Sum256(content)}, nil
}

// ErrBeyondGrant is the error of a Refusal.
var ErrBeyondGrant = errors.New("beyond the limits of the grant of the agent")

// Refusal says which limit of its grant a booking by an agent exceeds:
// "level", "account", "category", "amount", "rate", "kind" or "per_day".
type Refusal struct{ Reason string }

func (r Refusal) Error() string        { return ErrBeyondGrant.Error() + ": " + r.Reason }
func (r Refusal) Is(target error) bool { return target == ErrBeyondGrant }

// agentKinds are what agents may book or propose.
var agentKinds = []EntryKind{Spending, Earning, Transfer, Refund, Exchange}

// Limiter checks bookings by agents against their grants (ADR-0015). It
// returns how many bookings the agent may make a day in the space, or a
// Refusal.
type Limiter interface {
	Allow(ctx context.Context, scope space.Scope, entries []Entry) (perDay int, err error)
	// Beyond returns the limits of the grant of an agent in the space of
	// scope that entries exceed: account, category, amount or rate. It
	// returns a Refusal if the agent may not even propose there.
	Beyond(ctx context.Context, scope space.Scope, personID, agentID string, entries []Entry) ([]string, error)
}

// Receipt tells the caller of a command whether it was done before.
type Receipt struct{ Replayed bool }

type receiptKey struct{}

// WithReceipt returns a context whose commands fill in the receipt.
func WithReceipt(ctx context.Context) (context.Context, *Receipt) {
	r := &Receipt{}
	return context.WithValue(ctx, receiptKey{}, r), r
}

// ReceiptOf is the receipt of a context, or nil.
func ReceiptOf(ctx context.Context) *Receipt {
	r, _ := ctx.Value(receiptKey{}).(*Receipt)
	return r
}

// Store persists the ledger. A change records operation and audit event in the
// same transaction. If the operation was already done, it changes nothing and
// returns the ID of the first result; with another hash it is ErrOperation.
type Store interface {
	// CreateAccount also records the opening balance, if there is one.
	CreateAccount(ctx context.Context, scope space.Scope, op Operation, a Account, opening *Entry) (id string, err error)
	Accounts(ctx context.Context, scope space.Scope) ([]Account, error)
	// Account returns ErrAccount for accounts of other spaces, too.
	Account(ctx context.Context, scope space.Scope, id string) (Account, error)
	// AddCategories skips names that exist.
	AddCategories(ctx context.Context, scope space.Scope, categories []Account) error
	// UpdateAccount and SetClosed return ErrConflict for an old version.
	UpdateAccount(ctx context.Context, scope space.Scope, id string, version int64, d Details) error
	SetClosed(ctx context.Context, scope space.Scope, id string, version int64, closed, mustBeEmpty bool) error
	// Post records all entries or none and returns the ID of the last one. It
	// returns ErrAccount, ErrClosed, ErrRefund, ErrOpening, or ErrReversed if
	// an entry cannot be reversed.
	Post(ctx context.Context, scope space.Scope, op Operation, entries ...Entry) (id string, err error)
	// PostPair changes two spaces at once or neither. before is an active link
	// that ends, after a new one. The ID is that of the own entry.
	PostPair(ctx context.Context, op Operation, action string, own, other Change, before, after *Pair) (id string, err error)
	// Link returns nil if the entry never had one that still counts.
	Link(ctx context.Context, scope space.Scope, entryID string) (*Link, error)
	OpenMovements(ctx context.Context, scope space.Scope, kind EntryKind, near Date, amount money.Amount, limit int) ([]Entry, error)
	// MovementSums has the keys "sent" (positive) and "received" (negative).
	MovementSums(ctx context.Context, scope space.Scope, from, to Date) (map[string][]money.Amount, error)
	// InnerMovements returns the postings on the clearing account of current
	// movements whose other side is in one of the spaces, with the opposite
	// amount and in the same period.
	InnerMovements(ctx context.Context, scope space.Scope, among []space.Scope, from, to Date) ([]DatedPosting, error)
	// ForeignPostings returns those of current entries in other currencies, on
	// all accounts except those that hold money or belong to exchanges.
	ForeignPostings(ctx context.Context, scope space.Scope, home string, from, to Date) ([]DatedPosting, error)
	// Rates returns the current ones until a day, oldest first.
	Rates(ctx context.Context, scope space.Scope, until Date) ([]Rate, error)
	// Rate also finds those that were replaced, or returns ErrNoRate.
	Rate(ctx context.Context, scope space.Scope, id string) (Rate, error)
	// SaveRate ends the old rate, if any, and adds the new one, if any. It
	// returns ErrRateExists, or ErrConflict if the old one is not current.
	SaveRate(ctx context.Context, scope space.Scope, op Operation, oldID string, r *Rate) (id string, err error)
	// Transaction returns all entries, oldest first, or ErrNotFound.
	Transaction(ctx context.Context, scope space.Scope, id string) ([]Entry, error)
	// SetLabels adds a revision. It returns ErrConflict if it is not the next
	// one, and ErrNotFound if there is no such transaction.
	SetLabels(ctx context.Context, scope space.Scope, op Operation, transactionID string, l Labels) error
	// LabelHistory returns all revisions, oldest first.
	LabelHistory(ctx context.Context, scope space.Scope, transactionID string) ([]LabelChange, error)
	LabelNames(ctx context.Context, scope space.Scope) (LabelNames, error)
	// Search returns current versions, newest first.
	Search(ctx context.Context, scope space.Scope, f Filter, after *Cursor, limit int) ([]Entry, error)
	// Refunds returns the current refunds of an expense.
	Refunds(ctx context.Context, scope space.Scope, id string) ([]Entry, error)
	// AccountEntries returns current versions, or the last ones of deleted
	// transactions, newest first, with the balance after each.
	AccountEntries(ctx context.Context, scope space.Scope, accountID string, after *Cursor, deleted bool, limit int) ([]Entry, []money.Amount, error)
	// CategorySums adds up income and expenses of a period.
	CategorySums(ctx context.Context, scope space.Scope, from, to Date) (map[string][]money.Amount, error)
	// EntryIDs lists the entries between two days that count, by day and transaction.
	EntryIDs(ctx context.Context, scope space.Scope, from, to Date) ([]string, error)
	// Entries returns them in the order of the IDs.
	Entries(ctx context.Context, scope space.Scope, ids []string) ([]Entry, error)
	// HistoryParts returns parts in their own currency, oldest first.
	HistoryParts(ctx context.Context, scope space.Scope, from, to Date) ([]HistoryPart, error)
	// Records has every account that holds money and has something recorded or
	// imported. The periods can overlap.
	Records(ctx context.Context, scope space.Scope) (map[string]Records, error)
	// Rules are in the order in which they count.
	Rules(ctx context.Context, scope space.Scope) ([]Rule, error)
	// AddRule puts it first. It returns ErrRulesFull if there are most already.
	AddRule(ctx context.Context, scope space.Scope, op Operation, r Rule, most int) (id string, err error)
	// ChangeRule and DeleteRule return ErrNoRule, or ErrConflict for an old
	// version. OrderRules returns ErrConflict unless the IDs are those of all.
	ChangeRule(ctx context.Context, scope space.Scope, r Rule) error
	DeleteRule(ctx context.Context, scope space.Scope, id string, version int64) error
	OrderRules(ctx context.Context, scope space.Scope, ids []string) error
	// Frequencies counts the categories of counterparties, given by their keys.
	Frequencies(ctx context.Context, scope space.Scope, counterparties []string) ([]Frequency, error)
	// Categorize replaces the current versions by what change returns. It
	// returns ErrReversed if one has another version than in the choice.
	Categorize(ctx context.Context, scope space.Scope, op Operation, choices []Categorized, change func(old Entry, categoryID string) (reversal, next Entry, err error)) error
	// Propose stores a proposal. If its operation was proposed or booked
	// before with the same content, it returns that proposal and sets the
	// receipt; with other content it returns ErrOperation.
	Propose(ctx context.Context, scope space.Scope, p Proposal) (Proposal, error)
	// Proposal returns ErrNoProposal for one of another space.
	Proposal(ctx context.Context, scope space.Scope, id string) (Proposal, error)
	Proposals(ctx context.Context, scope space.Scope) ([]Proposal, error)
	// RefuseProposal returns ErrDecided unless it is open.
	RefuseProposal(ctx context.Context, scope space.Scope, id string) error
	// AgentOperation returns the proposal of an operation of the agent, or
	// a Proposal in state Booked if the agent booked it itself.
	AgentOperation(ctx context.Context, scope space.Scope, agentID, operation string) (Proposal, error)
	// AuditModel notes that a person asked the language model about a
	// transaction, without what was sent or answered.
	AuditModel(ctx context.Context, scope space.Scope, transactionID, outcome string) error
	// CreateImport keeps the file only if the space wants that.
	CreateImport(ctx context.Context, scope space.Scope, op Operation, im Import, rows []StatementRow, file []byte) (id string, err error)
	// Original returns ErrNoOriginal if the file is not kept, and records that
	// the person has it now.
	Original(ctx context.Context, scope space.Scope, importID string) (content []byte, format string, err error)
	// DeleteOriginal also removes the file from other imports made from it.
	DeleteOriginal(ctx context.Context, scope space.Scope, importID string) error
	DeleteOriginals(ctx context.Context, scope space.Scope) error
	// DeleteExpired removes files as KeptTooLong decides, and records each.
	DeleteExpired(ctx context.Context, now time.Time) error
	// Imports returns the newest first. All functions for one import return
	// ErrImport if there is none in this space.
	Imports(ctx context.Context, scope space.Scope) ([]Import, error)
	ImportContent(ctx context.Context, scope space.Scope, id string) (ImportContent, error)
	// SaveChoices and DeleteImport return ErrImportState unless it is a draft,
	// and ErrConflict for an old version.
	SaveChoices(ctx context.Context, scope space.Scope, id string, version int64, choices []Choice) error
	DeleteImport(ctx context.Context, scope space.Scope, id string, version int64) error
	// BookImport calls plan inside of the transaction that stores its result,
	// so nothing can change in between.
	BookImport(ctx context.Context, scope space.Scope, op Operation, id string, plan func(ImportContent, []Account) (Booking, error)) error
	// UndoImport returns an UndoError if a transaction was changed since. It
	// gets the entries from reverse, and from restore for transactions that the
	// import turned into transfers.
	UndoImport(ctx context.Context, scope space.Scope, op Operation, id string, reverse, restore func(Entry) Entry) error
	// Flow compares an account with a period of its statements.
	Flow(ctx context.Context, scope space.Scope, accountID string, from, to Date) (Flow, error)
	// LastEntries returns the last version of each transaction.
	LastEntries(ctx context.Context, scope space.Scope, transactionIDs []string) ([]Entry, error)
	// Entry returns ErrNotFound for entries of other spaces, too.
	Entry(ctx context.Context, scope space.Scope, id string) (Entry, error)
	// Balances adds up the postings on accounts until the end of each day.
	Balances(ctx context.Context, scope space.Scope, accountIDs []string, days ...Date) ([]map[string][]money.Amount, error)
}

// Service implements the use cases.
type Service struct {
	store   Store
	spaces  Spaces
	now     func() time.Time
	limiter Limiter
}

// NewService returns a service on a store.
func NewService(store Store, spaces Spaces) *Service {
	return &Service{store: store, spaces: spaces, now: time.Now}
}

// SetLimiter sets what checks bookings by agents. Without it, agents cannot
// book.
func (s *Service) SetLimiter(l Limiter) { s.limiter = l }

// limit checks entries that an agent is about to book; people pass.
func (s *Service) limit(ctx context.Context, scope space.Scope, op *Operation, entries ...Entry) error {
	if scope.AgentID() == "" {
		return nil
	}
	for _, e := range entries {
		// Opening balances, journal entries and movements to other spaces
		// are for people.
		if !slices.Contains(agentKinds, e.Kind) {
			return Refusal{"kind"}
		}
	}
	if s.limiter == nil {
		return Refusal{"level"}
	}
	perDay, err := s.limiter.Allow(ctx, scope, entries)
	if err != nil {
		return err
	}
	op.Agent, op.PerDay = scope.AgentID(), perDay
	return nil
}

// Post records an entry of any form. People use Record instead.
func (s *Service) Post(ctx context.Context, scope space.Scope, operation string, d Draft) (Entry, error) {
	if !scope.CanAsPerson(space.Post) {
		return Entry{}, space.ErrForbidden
	}
	if err := d.validate(); err != nil {
		return Entry{}, err
	}
	type line struct {
		Account, Currency string
		Minor             int64
		Scale             int
	}
	content := []any{d.Date}
	for _, p := range d.Postings {
		content = append(content, line{p.AccountID, p.Amount.Currency(), p.Amount.Minor(), p.Amount.Scale()})
	}
	op, err := NewOperation(scope, operation, "entry.post", content)
	if err != nil {
		return Entry{}, err
	}
	return s.post(ctx, scope, op, Entry{Kind: Journal, Draft: d})
}

// Reverse cancels an entry with a new one of the same day that has the
// opposite amounts.
func (s *Service) Reverse(ctx context.Context, scope space.Scope, operation, entryID string) (Entry, error) {
	if !scope.CanAsPerson(space.Post) {
		return Entry{}, space.ErrForbidden
	}
	op, err := NewOperation(scope, operation, "entry.reverse", entryID)
	if err != nil {
		return Entry{}, err
	}
	original, err := s.store.Entry(ctx, scope, entryID)
	if err != nil {
		return Entry{}, err
	}
	return s.post(ctx, scope, op, original.opposite())
}

func (s *Service) post(ctx context.Context, scope space.Scope, op Operation, e Entry) (Entry, error) {
	id, err := s.store.Post(ctx, scope, op, s.stamp(scope, e))
	if err != nil {
		return Entry{}, err
	}
	return s.store.Entry(ctx, scope, id)
}

// Entry returns one entry.
func (s *Service) Entry(ctx context.Context, scope space.Scope, id string) (Entry, error) {
	return s.store.Entry(ctx, scope, id)
}

// Balances returns the balance of each account with postings, one amount per
// currency.
func (s *Service) Balances(ctx context.Context, scope space.Scope, until Date) (map[string][]money.Amount, error) {
	if _, err := ParseDate(string(until)); err != nil {
		return nil, err
	}
	accounts, err := s.store.Accounts(ctx, scope)
	if err != nil {
		return nil, err
	}
	balances, err := s.store.Balances(ctx, scope, accountIDs(accounts, func(Account) bool { return true }), until)
	if err != nil {
		return nil, err
	}
	return balances[0], nil
}

func accountIDs(accounts []Account, which func(Account) bool) []string {
	ids := []string{}
	for _, a := range accounts {
		if which(a) {
			ids = append(ids, a.ID)
		}
	}
	return ids
}
