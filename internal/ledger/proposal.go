package ledger

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
	"uuid"

	"github.com/pblumer/moolah/internal/space"
)

// Proposals of agents (ADR-0015, M5.5). An agent proposes a command that a
// person approves or refuses. Approving checks everything again and books
// the command with the operation ID it was proposed with.

// ProposalDays is how long a proposal waits for a decision.
const ProposalDays = 7

// The commands an agent can propose, named like their operations.
const (
	ProposeRecord     = "transaction.record"
	ProposeCategorize = "inbox.categorize"
	ProposeReverse    = "transaction.delete"
)

// The states of a proposal. Booked means its operation was booked, by an
// approval or because the agent booked it itself later.
const (
	Proposed = "proposed"
	Booked   = "booked"
	Refused  = "refused"
	Expired  = "expired"
)

var (
	ErrNoProposal = errors.New("no such proposal")
	ErrDecided    = errors.New("the proposal was decided, has expired or was booked")
	ErrProposal   = errors.New("a proposal needs a known command and a reason of at most 500 characters")
)

// Proposal is a command of an agent that waits for a person.
type Proposal struct {
	ID        string `json:"id"`
	AgentID   string `json:"agent_id"`
	AgentName string `json:"agent_name"`
	// PersonID is the person of the agent.
	PersonID  string          `json:"-"`
	Operation string          `json:"operation"`
	Kind      string          `json:"kind"`
	Input     json.RawMessage `json:"input"`
	// Hash identifies the exact command, in hexadecimal; an approval names it.
	Hash string `json:"hash"`
	// Reasons are the limits of the grant the command was beyond, if any:
	// account, category, amount, rate, per_day.
	Reasons []string  `json:"reasons"`
	Why     string    `json:"why"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	State   string    `json:"state"`
	// DecidedBy and Decided are set once a person decided.
	DecidedBy string    `json:"-"`
	Decided   time.Time `json:"decided,omitzero"`
	// TransactionID is the transaction it booked or changed, once booked.
	TransactionID string `json:"transaction_id,omitempty"`
}

// command is a proposed command, checked: the entries it books, and how.
type command struct {
	entries []Entry
	book    func(ctx context.Context, op Operation) (string, error)
}

// Propose stores a command of an agent for a person to approve. because is
// the limit that refused it as a booking, if one did. The same operation with
// the same input returns the first proposal, or what became of it.
func (s *Service) Propose(ctx context.Context, scope space.Scope, operation, kind string, input any, why, because string) (Proposal, error) {
	if scope.AgentID() == "" || !scope.Can(space.View) {
		return Proposal{}, space.ErrForbidden
	}
	why, err := proposalReason(why)
	if err != nil {
		return Proposal{}, err
	}
	op, err := NewOperation(scope, operation, kind, input)
	if err != nil {
		return Proposal{}, err
	}
	c, err := s.proposed(ctx, scope, kind, input)
	if err != nil {
		return Proposal{}, err
	}
	if s.limiter == nil {
		return Proposal{}, Refusal{"level"}
	}
	reasons, err := s.limiter.Beyond(ctx, scope, scope.PersonID(), scope.AgentID(), c.entries)
	if err != nil {
		return Proposal{}, err
	}
	if because != "" && !slices.Contains(reasons, because) {
		reasons = append(reasons, because)
	}
	content, err := json.Marshal(input)
	if err != nil {
		return Proposal{}, err
	}
	now := s.now()
	return s.store.Propose(ctx, scope, Proposal{ID: uuid.NewV7().String(), AgentID: scope.AgentID(), PersonID: scope.PersonID(),
		Operation: op.ID, Kind: kind, Input: content, Hash: hex.EncodeToString(op.Hash[:]), Reasons: reasons, Why: why,
		Created: now, Expires: now.AddDate(0, 0, ProposalDays)})
}

func proposalReason(why string) (string, error) {
	why = strings.TrimSpace(why)
	if !utf8.ValidString(why) || utf8.RuneCountInString(why) > 500 || strings.ContainsFunc(why, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }) {
		return "", ErrProposal
	}
	return why, nil
}

// proposed checks a command as an agent may give it and returns what it books.
func (s *Service) proposed(ctx context.Context, scope space.Scope, kind string, input any) (command, error) {
	var c command
	switch in := input.(type) {
	case Input:
		if kind != ProposeRecord {
			return c, ErrProposal
		}
		if in.OtherSpaceID != "" {
			return c, Refusal{"kind"} // movements to other spaces are for people
		}
		e, err := s.prepareRecord(ctx, scope, in)
		if err != nil {
			return c, err
		}
		c.entries = []Entry{s.stamp(scope, e)}
		c.book = func(ctx context.Context, op Operation) (string, error) {
			h, err := s.record(ctx, scope, op, e, in)
			return h.ID, err
		}
	case []Categorized:
		if kind != ProposeCategorize {
			return c, ErrProposal
		}
		change, err := s.categorizing(ctx, scope, in)
		if err != nil {
			return c, err
		}
		if c.entries, err = s.categorized(ctx, scope, in, change); err != nil {
			return c, err
		}
		c.book = func(ctx context.Context, op Operation) (string, error) {
			return in[0].TransactionID, s.store.Categorize(ctx, scope, op, in, change)
		}
	case []string:
		if kind != ProposeReverse || len(in) != 2 {
			return c, ErrProposal
		}
		old, err := s.version(ctx, scope, in[0], in[1])
		if err != nil {
			return c, err
		}
		c.entries = []Entry{s.stamp(scope, old.opposite())}
		c.book = func(ctx context.Context, op Operation) (string, error) {
			h, err := s.delete(ctx, scope, op, in[0], old)
			return h.ID, err
		}
	default:
		return c, ErrProposal
	}
	for _, e := range c.entries {
		if !slices.Contains(agentKinds, e.Kind) {
			return c, Refusal{"kind"}
		}
	}
	return c, nil
}

// decode reads the stored input of a proposal.
func decode(kind string, raw json.RawMessage) (any, error) {
	var err error
	switch kind {
	case ProposeRecord:
		var in Input
		err = json.Unmarshal(raw, &in)
		return in, err
	case ProposeCategorize:
		var in []Categorized
		err = json.Unmarshal(raw, &in)
		return in, err
	case ProposeReverse:
		var in []string
		err = json.Unmarshal(raw, &in)
		return in, err
	}
	return nil, ErrProposal
}

// Proposals returns those of a space, the open ones first.
func (s *Service) Proposals(ctx context.Context, scope space.Scope) ([]Proposal, error) {
	if !scope.CanAsPerson(space.Post) {
		return nil, space.ErrForbidden
	}
	return s.store.Proposals(ctx, scope)
}

// Approve books a proposal as it was proposed, if hash still names it, the
// grant of the agent and the role of its person still allow it, it is beyond
// no limit that did not make it a proposal, and the versions it refers to are
// still current. The booking uses the operation ID of the proposal, so it
// happens once.
func (s *Service) Approve(ctx context.Context, scope space.Scope, id, hash string) (Proposal, error) {
	p, err := s.openProposal(ctx, scope, id, hash)
	if err != nil {
		return Proposal{}, err
	}
	input, err := decode(p.Kind, p.Input)
	if err != nil {
		return Proposal{}, err
	}
	c, err := s.proposed(ctx, scope, p.Kind, input)
	if err != nil {
		return Proposal{}, err
	}
	if s.limiter == nil {
		return Proposal{}, Refusal{"level"}
	}
	reasons, err := s.limiter.Beyond(ctx, scope, p.PersonID, p.AgentID, c.entries)
	if err != nil {
		return Proposal{}, err
	}
	for _, r := range reasons {
		if !slices.Contains(p.Reasons, r) {
			return Proposal{}, Refusal{r}
		}
	}
	op := Operation{ID: p.Operation, Kind: p.Kind, Agent: p.AgentID, Proposal: p.ID}
	if _, err := hex.Decode(op.Hash[:], []byte(p.Hash)); err != nil {
		return Proposal{}, err
	}
	if _, err := c.book(ctx, op); err != nil {
		return Proposal{}, err
	}
	return s.store.Proposal(ctx, scope, id)
}

// Refuse ends a proposal without booking it.
func (s *Service) Refuse(ctx context.Context, scope space.Scope, id, hash string) (Proposal, error) {
	if _, err := s.openProposal(ctx, scope, id, hash); err != nil {
		return Proposal{}, err
	}
	if err := s.store.RefuseProposal(ctx, scope, id); err != nil {
		return Proposal{}, err
	}
	return s.store.Proposal(ctx, scope, id)
}

func (s *Service) openProposal(ctx context.Context, scope space.Scope, id, hash string) (Proposal, error) {
	if !scope.CanAsPerson(space.Post) {
		return Proposal{}, space.ErrForbidden
	}
	p, err := s.store.Proposal(ctx, scope, id)
	if err != nil {
		return Proposal{}, err
	}
	if p.State != Proposed {
		return Proposal{}, ErrDecided
	}
	if hash != p.Hash {
		return Proposal{}, ErrOperation // the person saw another command
	}
	return p, nil
}

// OperationOf tells an agent what became of one of its operations: a
// proposal in any state, or Booked with the transaction. Operations of
// others are ErrNoProposal.
func (s *Service) OperationOf(ctx context.Context, scope space.Scope, operation string) (Proposal, error) {
	if scope.AgentID() == "" || !scope.Can(space.View) {
		return Proposal{}, space.ErrForbidden
	}
	p, err := s.store.AgentOperation(ctx, scope, scope.AgentID(), operation)
	if err != nil || p.State != Booked || p.TransactionID != "" || p.Kind == "" {
		return p, err
	}
	// A categorization or reversal changed the transaction it names.
	input, err := decode(p.Kind, p.Input)
	switch in := input.(type) {
	case []Categorized:
		p.TransactionID = in[0].TransactionID
	case []string:
		p.TransactionID = in[0]
	}
	return p, err
}
