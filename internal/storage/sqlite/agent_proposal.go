package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/space"
)

// Proposals of agents (M5.5). The state is derived: booked if the operation
// table has the operation with the same content, else refused, expired or
// proposed.

const selectProposal = `SELECT p.id, p.agent_id, a.name, a.person_id, p.operation_id, p.kind, p.input, p.content_hash,
	p.reasons, p.why, p.created_at, p.expires_at, coalesce(p.decision, ''), coalesce(p.decided_by, ''),
	coalesce(p.decided_at, ''), coalesce(o.result_id, ''), coalesce(e.transaction_id, '')
	FROM proposal p JOIN agent a ON a.id = p.agent_id
	LEFT JOIN operation o ON o.space_id = p.space_id AND o.id = p.operation_id AND o.content_hash = p.content_hash
	LEFT JOIN entry e ON e.space_id = o.space_id AND e.id = o.result_id`

func (s *Store) Propose(ctx context.Context, scope space.Scope, p ledger.Proposal) (ledger.Proposal, error) {
	hash, err := hex.DecodeString(p.Hash)
	if err != nil || len(hash) != 32 {
		return ledger.Proposal{}, ledger.ErrProposal
	}
	reasons, err := json.Marshal(p.Reasons)
	if err != nil {
		return ledger.Proposal{}, err
	}
	errDone := errors.New("proposed or booked before")
	id := p.ID
	err = s.record(ctx, event{person: scope.PersonID(), agent: scope.AgentID(), action: "proposal.created", space: scope.SpaceID(), subject: p.ID}, func(tx *sql.Tx) error {
		// The operation and the proposal share their IDs: whichever came
		// first decides.
		var first []byte
		err := tx.QueryRowContext(ctx, `SELECT content_hash FROM operation WHERE space_id = ? AND id = ?
			UNION ALL SELECT content_hash FROM proposal WHERE space_id = ? AND operation_id = ?`,
			scope.SpaceID(), p.Operation, scope.SpaceID(), p.Operation).Scan(&first)
		if err == nil {
			if !bytes.Equal(first, hash) {
				return ledger.ErrOperation
			}
			return errDone
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO proposal (id, space_id, agent_id, operation_id, kind, input, content_hash,
			reasons, why, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.ID, scope.SpaceID(), p.AgentID, p.Operation, p.Kind, string(p.Input), hash, string(reasons), p.Why,
			stamp(p.Created), stamp(p.Expires))
		return err
	})
	if errors.Is(err, errDone) {
		if r := ledger.ReceiptOf(ctx); r != nil {
			r.Replayed = true
		}
		return s.AgentOperation(ctx, scope, p.AgentID, p.Operation)
	}
	if err != nil {
		return ledger.Proposal{}, err
	}
	return s.Proposal(ctx, scope, id)
}

func (s *Store) Proposal(ctx context.Context, scope space.Scope, id string) (ledger.Proposal, error) {
	return s.oneProposal(ctx, selectProposal+" WHERE p.space_id = ? AND p.id = ?", scope.SpaceID(), id)
}

func (s *Store) Proposals(ctx context.Context, scope space.Scope) ([]ledger.Proposal, error) {
	all, err := s.proposals(ctx, selectProposal+" WHERE p.space_id = ? ORDER BY p.created_at DESC LIMIT 500", scope.SpaceID())
	if err != nil {
		return nil, err
	}
	open := make([]ledger.Proposal, 0, len(all))
	var closed []ledger.Proposal
	for _, p := range all {
		if p.State == ledger.Proposed {
			open = append(open, p)
		} else {
			closed = append(closed, p)
		}
	}
	return append(open, closed...), nil
}

func (s *Store) RefuseProposal(ctx context.Context, scope space.Scope, id string) error {
	return s.record(ctx, event{person: scope.PersonID(), action: "proposal.refused", space: scope.SpaceID(), subject: id}, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE proposal SET decision = 'refused', decided_by = ?, decided_at = ?
			WHERE space_id = ? AND id = ? AND decision IS NULL AND expires_at > ?
			AND NOT EXISTS (SELECT 1 FROM operation o WHERE o.space_id = proposal.space_id AND o.id = proposal.operation_id)`,
			scope.PersonID(), now(), scope.SpaceID(), id, now())
		return expectOne(res, err, ledger.ErrDecided)
	})
}

func (s *Store) AgentOperation(ctx context.Context, scope space.Scope, agentID, operation string) (ledger.Proposal, error) {
	p, err := s.oneProposal(ctx, selectProposal+" WHERE p.space_id = ? AND p.operation_id = ? AND p.agent_id = ?",
		scope.SpaceID(), operation, agentID)
	if !errors.Is(err, ledger.ErrNoProposal) {
		return p, err
	}
	var transaction string
	err = s.db.QueryRowContext(ctx, `SELECT coalesce(e.transaction_id, '') FROM operation o
		JOIN agent_operation a ON a.space_id = o.space_id AND a.operation_id = o.id
		LEFT JOIN entry e ON e.space_id = o.space_id AND e.id = o.result_id
		WHERE o.space_id = ? AND o.id = ? AND a.agent_id = ?`,
		scope.SpaceID(), operation, agentID).Scan(&transaction)
	if errors.Is(err, sql.ErrNoRows) {
		return ledger.Proposal{}, ledger.ErrNoProposal
	}
	if err != nil {
		return ledger.Proposal{}, err
	}
	return ledger.Proposal{AgentID: agentID, Operation: operation, State: ledger.Booked, TransactionID: transaction, Reasons: []string{}}, nil
}

// approveProposal marks the proposal approved in the transaction that books
// its operation.
func approveProposal(ctx context.Context, tx *sql.Tx, scope space.Scope, op ledger.Operation) error {
	res, err := tx.ExecContext(ctx, `UPDATE proposal SET decision = 'approved', decided_by = ?, decided_at = ?
		WHERE space_id = ? AND id = ? AND operation_id = ? AND content_hash = ? AND decision IS NULL AND expires_at > ?`,
		scope.PersonID(), now(), scope.SpaceID(), op.Proposal, op.ID, op.Hash[:], now())
	if err := expectOne(res, err, ledger.ErrDecided); err != nil {
		return err
	}
	return insertEvent(ctx, tx, event{person: scope.PersonID(), action: "proposal.approved", space: scope.SpaceID(), subject: op.Proposal})
}

// proposedOtherwise refuses an operation whose ID a proposal has with other
// content.
func proposedOtherwise(ctx context.Context, tx *sql.Tx, scope space.Scope, op ledger.Operation) error {
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM proposal WHERE space_id = ? AND operation_id = ? AND content_hash != ?",
		scope.SpaceID(), op.ID, op.Hash[:]).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ledger.ErrOperation
	}
	return nil
}

func (s *Store) oneProposal(ctx context.Context, query string, args ...any) (ledger.Proposal, error) {
	out, err := s.proposals(ctx, query, args...)
	if err != nil {
		return ledger.Proposal{}, err
	}
	if len(out) != 1 {
		return ledger.Proposal{}, ledger.ErrNoProposal
	}
	return out[0], nil
}

func (s *Store) proposals(ctx context.Context, query string, args ...any) ([]ledger.Proposal, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	at := time.Now()
	out := []ledger.Proposal{}
	for rows.Next() {
		var p ledger.Proposal
		var input, reasons, created, expires, decision, decided, result string
		var hash []byte
		if err := rows.Scan(&p.ID, &p.AgentID, &p.AgentName, &p.PersonID, &p.Operation, &p.Kind, &input, &hash,
			&reasons, &p.Why, &created, &expires, &decision, &p.DecidedBy, &decided, &result, &p.TransactionID); err != nil {
			return nil, err
		}
		p.Input, p.Hash = json.RawMessage(input), hex.EncodeToString(hash)
		if err := json.Unmarshal([]byte(reasons), &p.Reasons); err != nil {
			return nil, err
		}
		for _, t := range []struct {
			text   string
			target *time.Time
		}{{created, &p.Created}, {expires, &p.Expires}, {decided, &p.Decided}} {
			if t.text == "" {
				continue
			}
			if *t.target, err = time.Parse(timeFormat, t.text); err != nil {
				return nil, err
			}
		}
		switch {
		case result != "":
			p.State = ledger.Booked
		case decision == "refused":
			p.State = ledger.Refused
		case !p.Expires.After(at):
			p.State = ledger.Expired
		default:
			p.State = ledger.Proposed
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
