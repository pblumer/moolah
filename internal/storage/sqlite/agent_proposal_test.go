package sqlite

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/agent"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

// TestAgentProposals goes through every way a proposal can end (M5.5): approved,
// refused, expired, approved after the grant was narrowed or the transaction
// changed, approved twice, and the same operation with other input.
func TestAgentProposals(t *testing.T) {
	t.Parallel()
	s, _, _ := newStore(t)
	ctx := t.Context()
	b := newBook(t, s, "anna")
	spaces := space.NewService(s)
	books := ledger.NewService(s, spaces)
	agents := agent.NewService(s, spaces, books)
	books.SetLimiter(agents)
	bank, other := b.account(t, ledger.Asset, "CHF"), b.account(t, ledger.Asset, "CHF")
	food, fees := b.account(t, ledger.Expense, ""), b.account(t, ledger.Expense, "")
	none := uuid.NewV7().String()
	if _, err := s.CreateAccount(ctx, b.scope, ledger.Operation{ID: none}, ledger.Account{ID: none, Kind: ledger.Category, Type: ledger.Expense,
		Details: ledger.Details{Name: "Not categorized"}, Version: 1, Uncategorized: true}, nil); err != nil {
		t.Fatal(err)
	}
	grant := agent.GrantInput{SpaceID: b.scope.SpaceID(), Level: agent.Book, Accounts: []string{bank}, Categories: []string{food}, Max: "100", PerDay: 5}
	bot, _, err := agents.Create(ctx, "anna", agent.Input{Name: "Bookkeeper", Grants: []agent.GrantInput{grant}})
	if err != nil {
		t.Fatal(err)
	}
	scope, _, err := agents.Scope(ctx, bot, b.scope.SpaceID(), space.Post)
	if err != nil {
		t.Fatal(err)
	}
	propose := func(op string, in ledger.Input, because string) ledger.Proposal {
		t.Helper()
		p, err := books.Propose(ctx, scope, op, ledger.ProposeRecord, in, "the receipt of the bakery", because)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	state := func(op string) ledger.Proposal {
		t.Helper()
		p, err := books.OperationOf(ctx, scope, op)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	transactions := func() int {
		t.Helper()
		var n int
		if err := s.db.QueryRowContext(ctx, "SELECT count(DISTINCT transaction_id) FROM entry WHERE space_id = ?", b.scope.SpaceID()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// A booking beyond the largest amount becomes a proposal.
	op := uuid.New().String()
	big := spend(bank, "2026-03-02", food, "250")
	if _, err := books.Record(ctx, scope, op, big); !errors.Is(err, ledger.ErrBeyondGrant) {
		t.Fatal(err)
	}
	p := propose(op, big, "amount")
	if p.State != ledger.Proposed || !slices.Equal(p.Reasons, []string{"amount"}) || p.AgentName != "Bookkeeper" ||
		!p.Expires.Equal(p.Created.AddDate(0, 0, ledger.ProposalDays)) {
		t.Fatalf("%+v", p)
	}
	if again := propose(op, big, "amount"); again.ID != p.ID {
		t.Error("the same operation made a second proposal")
	}
	if _, err := books.Propose(ctx, scope, op, ledger.ProposeRecord, spend(bank, "2026-03-02", food, "251"), "", ""); !errors.Is(err, ledger.ErrOperation) {
		t.Error("the operation of a proposal with other input:", err)
	}
	if _, err := books.Record(ctx, scope, op, spend(bank, "2026-03-02", food, "1")); !errors.Is(err, ledger.ErrOperation) {
		t.Error("the operation of a proposal booked with other input:", err)
	}
	if got := state(op); got.State != ledger.Proposed || got.ID != p.ID {
		t.Errorf("%+v", got)
	}

	// Only people approve, and only what they saw.
	if _, err := books.Approve(ctx, scope, p.ID, p.Hash); !errors.Is(err, space.ErrForbidden) {
		t.Error("the agent approved:", err)
	}
	other := "0"
	if strings.HasSuffix(p.Hash, other) {
		other = "1"
	}
	if _, err := books.Approve(ctx, b.scope, p.ID, p.Hash[:63]+other); !errors.Is(err, ledger.ErrOperation) {
		t.Error("approved another content:", err)
	}
	before := transactions()
	approved, err := books.Approve(ctx, b.scope, p.ID, p.Hash)
	if err != nil {
		t.Fatal(err)
	}
	if approved.State != ledger.Booked || approved.TransactionID == "" || transactions() != before+1 {
		t.Fatalf("%+v", approved)
	}
	if got := state(op); got.State != ledger.Booked || got.TransactionID != approved.TransactionID {
		t.Errorf("%+v", got)
	}
	if _, err := books.Approve(ctx, b.scope, p.ID, p.Hash); !errors.Is(err, ledger.ErrDecided) {
		t.Error("approved twice:", err)
	}
	if _, err := books.Refuse(ctx, b.scope, p.ID, p.Hash); !errors.Is(err, ledger.ErrDecided) {
		t.Error("refused after the approval:", err)
	}
	if again, err := books.Propose(ctx, scope, op, ledger.ProposeRecord, big, "the receipt of the bakery", "amount"); err != nil || again.State != ledger.Booked {
		t.Errorf("proposed again after the booking: %+v %v", again, err)
	}
	if transactions() != before+1 {
		t.Error("booked more than once")
	}
	// An approval does not count for the day of the agent.
	var counted int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM agent_booking").Scan(&counted); err != nil || counted != 0 {
		t.Error("an approval counted for the day:", counted, err)
	}

	// Refused.
	refusedOp := uuid.New().String()
	r := propose(refusedOp, spend(bank, "2026-03-02", fees, "5"), "")
	if !slices.Equal(r.Reasons, []string{"category"}) {
		t.Error(r.Reasons)
	}
	if r, err = books.Refuse(ctx, b.scope, r.ID, r.Hash); err != nil || r.State != ledger.Refused {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := books.Approve(ctx, b.scope, r.ID, r.Hash); !errors.Is(err, ledger.ErrDecided) {
		t.Error("approved after the refusal:", err)
	}
	if got := state(refusedOp); got.State != ledger.Refused {
		t.Errorf("%+v", got)
	}

	// Expired: stored as if proposed eight days ago.
	oldOp, small := uuid.New().String(), spend(bank, "2026-03-02", fees, "6")
	operation, err := ledger.NewOperation(scope, oldOp, ledger.ProposeRecord, small)
	if err != nil {
		t.Fatal(err)
	}
	input, err := json.Marshal(small)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Now().AddDate(0, 0, -8)
	old, err := s.Propose(ctx, scope, ledger.Proposal{ID: uuid.NewV7().String(), AgentID: bot.ID, Operation: oldOp, Kind: ledger.ProposeRecord,
		Input: input, Hash: hexOf(operation.Hash), Reasons: []string{"category"}, Created: created, Expires: created.AddDate(0, 0, ledger.ProposalDays)})
	if err != nil || old.State != ledger.Expired {
		t.Fatalf("%+v %v", old, err)
	}
	for name, decide := range map[string]func() (ledger.Proposal, error){
		"approved": func() (ledger.Proposal, error) { return books.Approve(ctx, b.scope, old.ID, old.Hash) },
		"refused":  func() (ledger.Proposal, error) { return books.Refuse(ctx, b.scope, old.ID, old.Hash) },
	} {
		if _, err := decide(); !errors.Is(err, ledger.ErrDecided) {
			t.Errorf("%s after it expired: %v", name, err)
		}
	}

	// The store checks again in the transaction of the booking, for a
	// person who decides at the same moment.
	for name, decided := range map[string]ledger.Proposal{"approved": p, "refused": r, "expired": old} {
		var hash [32]byte
		copy(hash[:], unhex(t, decided.Hash))
		err := s.record(ctx, event{person: "anna", action: "test"}, func(tx *sql.Tx) error {
			return approveProposal(ctx, tx, b.scope, ledger.Operation{ID: decided.Operation, Hash: hash, Agent: bot.ID, Proposal: decided.ID})
		})
		if !errors.Is(err, ledger.ErrDecided) {
			t.Errorf("the store approved one that was %s: %v", name, err)
		}
	}

	// The grant was narrowed: the account is no longer allowed, which did
	// not make it a proposal.
	narrowOp := uuid.New().String()
	narrow := propose(narrowOp, spend(bank, "2026-03-02", food, "300"), "amount")
	grant.Accounts = []string{other}
	if bot, err = agents.Change(ctx, "anna", bot.ID, bot.Version, agent.Input{Name: bot.Name, Grants: []agent.GrantInput{grant}}); err != nil {
		t.Fatal(err)
	}
	before = transactions()
	var refusal ledger.Refusal
	if _, err := books.Approve(ctx, b.scope, narrow.ID, narrow.Hash); !errors.As(err, &refusal) || refusal.Reason != "account" || transactions() != before {
		t.Error("approved beyond the narrowed grant:", err)
	}
	// Read only: no proposal is approved any more.
	grant.Accounts = []string{bank}
	readOnly := agent.GrantInput{SpaceID: b.scope.SpaceID(), Level: agent.Read}
	if bot, err = agents.Change(ctx, "anna", bot.ID, bot.Version, agent.Input{Name: bot.Name, Grants: []agent.GrantInput{readOnly}}); err != nil {
		t.Fatal(err)
	}
	if _, err := books.Approve(ctx, b.scope, narrow.ID, narrow.Hash); !errors.As(err, &refusal) || refusal.Reason != "level" {
		t.Error("approved for an agent that only reads:", err)
	}
	if bot, err = agents.Change(ctx, "anna", bot.ID, bot.Version, agent.Input{Name: bot.Name, Grants: []agent.GrantInput{grant}}); err != nil {
		t.Fatal(err)
	}
	if approved, err := books.Approve(ctx, b.scope, narrow.ID, narrow.Hash); err != nil || approved.State != ledger.Booked {
		t.Errorf("approved with the grant restored: %+v %v", approved, err)
	}

	// The transaction changed after the proposal: a conflict.
	open, err := b.Record(ctx, b.scope, uuid.New().String(), spend(bank, "2026-03-03", none, "150"))
	if err != nil {
		t.Fatal(err)
	}
	choice := []ledger.Categorized{{TransactionID: open.ID, Version: open.Version, CategoryID: food}}
	if err := books.Categorize(ctx, scope, uuid.New().String(), choice); !errors.Is(err, ledger.ErrBeyondGrant) {
		t.Fatal(err)
	}
	categorizeOp := uuid.New().String()
	c, err := books.Propose(ctx, scope, categorizeOp, ledger.ProposeCategorize, choice, "", "amount")
	if err != nil || !slices.Equal(c.Reasons, []string{"amount"}) {
		t.Fatalf("%+v %v", c, err)
	}
	if err := b.Categorize(ctx, b.scope, uuid.New().String(), []ledger.Categorized{{TransactionID: open.ID, Version: open.Version, CategoryID: fees}}); err != nil {
		t.Fatal(err)
	}
	if _, err := books.Approve(ctx, b.scope, c.ID, c.Hash); !errors.Is(err, ledger.ErrReversed) && !errors.Is(err, ledger.ErrConflict) {
		t.Error("approved a categorization of a changed transaction:", err)
	}
	if got := state(categorizeOp); got.State != ledger.Proposed {
		t.Errorf("%+v", got)
	}

	// Approved by two people at once: booked once.
	twiceOp := uuid.New().String()
	twice := propose(twiceOp, spend(bank, "2026-03-04", food, "400"), "amount")
	before = transactions()
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() { _, errs[i] = books.Approve(ctx, b.scope, twice.ID, twice.Hash) })
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if !errors.Is(err, ledger.ErrDecided) {
			t.Error(err)
		}
	}
	if ok == 0 || transactions() != before+1 {
		t.Errorf("%d approvals, %d transactions booked", ok, transactions()-before)
	}

	// An agent with a grant to propose: every account is beyond it.
	proposer, _, err := agents.Create(ctx, "anna", agent.Input{Name: "Proposer", Grants: []agent.GrantInput{{SpaceID: b.scope.SpaceID(), Level: agent.Propose}}})
	if err != nil {
		t.Fatal(err)
	}
	viewing, _, err := agents.Scope(ctx, proposer, b.scope.SpaceID(), space.View)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := books.Record(ctx, viewing, uuid.New().String(), big); !errors.Is(err, space.ErrForbidden) {
		t.Error("an agent that proposes booked:", err)
	}
	q, err := books.Propose(ctx, viewing, uuid.New().String(), ledger.ProposeRecord, spend(bank, "2026-03-05", food, "7"), "", "")
	if err != nil || !slices.Equal(q.Reasons, []string{"account", "category", "amount"}) {
		t.Fatalf("%+v %v", q, err)
	}
	if q, err = books.Approve(ctx, b.scope, q.ID, q.Hash); err != nil || q.State != ledger.Booked {
		t.Errorf("%+v %v", q, err)
	}
	// Movements to other spaces and opening balances are for people.
	if _, err := books.Propose(ctx, viewing, uuid.New().String(), ledger.ProposeRecord,
		ledger.Input{Kind: ledger.OpeningBalance, Date: "2026-03-02", AccountID: other, Amount: "1"}, "", ""); !errors.As(err, &refusal) || refusal.Reason != "kind" {
		t.Error("proposed an opening balance:", err)
	}

	// Another agent does not see the operations of this one.
	if _, err := books.OperationOf(ctx, viewing, op); !errors.Is(err, ledger.ErrNoProposal) {
		t.Error("another agent saw an operation:", err)
	}
	list, err := books.Proposals(ctx, b.scope)
	if err != nil || len(list) != 7 || list[0].State != ledger.Proposed {
		t.Errorf("%d proposals, %v", len(list), err)
	}
	if _, err := books.Proposals(ctx, scope); !errors.Is(err, space.ErrForbidden) {
		t.Error("an agent listed the proposals:", err)
	}
}

func hexOf(hash [32]byte) string { return hex.EncodeToString(hash[:]) }

func unhex(t *testing.T, text string) []byte {
	t.Helper()
	b, err := hex.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
