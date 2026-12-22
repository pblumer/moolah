package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/pblumer/moolah/internal/agent"
	"github.com/pblumer/moolah/internal/money"
)

var _ agent.Store = (*Store)(nil)

func (s *Store) CreateAgent(ctx context.Context, a agent.Agent, token agent.TokenHash) error {
	return s.record(ctx, event{person: a.PersonID, action: "agent.created", subject: a.ID}, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent (id, person_id, name, token_hash, expires_at, version, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, a.ID, a.PersonID, a.Name, token[:], stamp(a.Expires), a.Version, stamp(a.Created)); err != nil {
			return err
		}
		return insertGrants(ctx, tx, a)
	})
}

func insertGrants(ctx context.Context, tx *sql.Tx, a agent.Agent) error {
	for _, g := range a.Grants {
		var maxMinor, scale, perDay sql.NullInt64
		var currency sql.NullString
		if g.Level == agent.Book {
			maxMinor = sql.NullInt64{Int64: g.Max.Minor(), Valid: true}
			scale = sql.NullInt64{Int64: int64(g.Max.Scale()), Valid: true}
			currency = sql.NullString{String: g.Max.Currency(), Valid: true}
			perDay = sql.NullInt64{Int64: int64(g.PerDay), Valid: true}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO agent_grant (agent_id, space_id, level, max_minor, currency, scale, per_day)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, a.ID, g.SpaceID, g.Level, maxMinor, currency, scale, perDay); err != nil {
			return err
		}
		for _, id := range append(append([]string{}, g.Accounts...), g.Categories...) {
			if _, err := tx.ExecContext(ctx, "INSERT INTO agent_grant_account (agent_id, space_id, account_id) VALUES (?, ?, ?)",
				a.ID, g.SpaceID, id); err != nil {
				return err
			}
		}
	}
	return nil
}

const selectAgent = `SELECT id, person_id, name, expires_at, coalesce(revoked_at, ''), coalesce(last_used_at, ''), version, created_at FROM agent`

func (s *Store) Agents(ctx context.Context, personID string) ([]agent.Agent, error) {
	return s.agents(ctx, selectAgent+" WHERE person_id = ? ORDER BY created_at, id", personID)
}

func (s *Store) Agent(ctx context.Context, personID, id string) (agent.Agent, error) {
	return s.oneAgent(ctx, selectAgent+" WHERE person_id = ? AND id = ?", personID, id)
}

func (s *Store) AgentByToken(ctx context.Context, token agent.TokenHash) (agent.Agent, error) {
	return s.oneAgent(ctx, selectAgent+" WHERE token_hash = ?", token[:])
}

func (s *Store) oneAgent(ctx context.Context, query string, args ...any) (agent.Agent, error) {
	out, err := s.agents(ctx, query, args...)
	if err != nil {
		return agent.Agent{}, err
	}
	if len(out) != 1 {
		return agent.Agent{}, agent.ErrNotFound
	}
	return out[0], nil
}

func (s *Store) agents(ctx context.Context, query string, args ...any) ([]agent.Agent, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []agent.Agent{}
	for rows.Next() {
		var a agent.Agent
		var expires, revoked, used, created string
		if err := rows.Scan(&a.ID, &a.PersonID, &a.Name, &expires, &revoked, &used, &a.Version, &created); err != nil {
			return nil, err
		}
		for _, v := range []struct {
			text   string
			target *time.Time
		}{{expires, &a.Expires}, {revoked, &a.Revoked}, {used, &a.LastUsed}, {created, &a.Created}} {
			if v.text == "" {
				continue
			}
			if *v.target, err = time.Parse(timeFormat, v.text); err != nil {
				return nil, err
			}
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Grants, err = s.grants(ctx, out[i].ID); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) grants(ctx context.Context, agentID string) ([]agent.Grant, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT g.space_id, g.level, g.max_minor, g.currency, g.scale, g.per_day
		FROM agent_grant g JOIN space s ON s.id = g.space_id WHERE g.agent_id = ? ORDER BY s.created_at, s.id`, agentID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []agent.Grant{}
	for rows.Next() {
		g := agent.Grant{Accounts: []string{}, Categories: []string{}}
		var maxMinor, scale, perDay sql.NullInt64
		var currency sql.NullString
		if err := rows.Scan(&g.SpaceID, &g.Level, &maxMinor, &currency, &scale, &perDay); err != nil {
			return nil, err
		}
		if maxMinor.Valid {
			if g.Max, err = money.Restore(maxMinor.Int64, currency.String, int(scale.Int64)); err != nil {
				return nil, err
			}
			g.PerDay = int(perDay.Int64)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()
	for i, g := range out {
		ids, err := s.db.QueryContext(ctx, `SELECT a.id, a.kind = 'category' FROM agent_grant_account g JOIN account a ON a.id = g.account_id
			WHERE g.agent_id = ? AND g.space_id = ? ORDER BY a.id`, agentID, g.SpaceID)
		if err != nil {
			return nil, err
		}
		for ids.Next() {
			var id string
			var category bool
			if err := ids.Scan(&id, &category); err != nil {
				_ = ids.Close()
				return nil, err
			}
			if category {
				out[i].Categories = append(out[i].Categories, id)
			} else {
				out[i].Accounts = append(out[i].Accounts, id)
			}
		}
		if err := errors.Join(ids.Err(), ids.Close()); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// changeAgent updates one current agent of the person and audits it.
func (s *Store) changeAgent(ctx context.Context, a agent.Agent, action string, f func(tx *sql.Tx) error, statement string, args ...any) error {
	return s.record(ctx, event{person: a.PersonID, action: action, subject: a.ID}, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, statement+", version = version + 1 WHERE id = ? AND person_id = ? AND version = ? AND revoked_at IS NULL",
			append(args, a.ID, a.PersonID, a.Version)...)
		if err := expectOne(res, err, agent.ErrConflict); err != nil {
			return err
		}
		if f == nil {
			return nil
		}
		return f(tx)
	})
}

func (s *Store) ChangeAgent(ctx context.Context, a agent.Agent) error {
	return s.changeAgent(ctx, a, "agent.changed", func(tx *sql.Tx) error {
		for _, statement := range []string{"DELETE FROM agent_grant_account WHERE agent_id = ?", "DELETE FROM agent_grant WHERE agent_id = ?"} {
			if _, err := tx.ExecContext(ctx, statement, a.ID); err != nil {
				return err
			}
		}
		return insertGrants(ctx, tx, a)
	}, "UPDATE agent SET name = ?", a.Name)
}

func (s *Store) RenewAgent(ctx context.Context, a agent.Agent, token agent.TokenHash) error {
	return s.changeAgent(ctx, a, "agent.renewed", nil, "UPDATE agent SET token_hash = ?, expires_at = ?", token[:], stamp(a.Expires))
}

func (s *Store) RevokeAgent(ctx context.Context, a agent.Agent) error {
	return s.changeAgent(ctx, a, "agent.revoked", nil, "UPDATE agent SET revoked_at = ?", stamp(a.Revoked))
}

func (s *Store) TouchAgent(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE agent SET last_used_at = ? WHERE id = ? AND revoked_at IS NULL", stamp(at), id)
	return err
}

func (s *Store) AuditAgent(ctx context.Context, agentID, spaceID, action, outcome string) error {
	return s.record(ctx, event{agent: agentID, action: action, outcome: outcome, space: spaceID}, func(*sql.Tx) error { return nil })
}

func (s *Store) CountReads(ctx context.Context, agentID, spaceID, day string, rows, limit int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "DELETE FROM agent_read WHERE day < ?", day); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO agent_read (agent_id, space_id, day, rows) SELECT ?, ?, ?, ? WHERE ? <= ?
		ON CONFLICT DO UPDATE SET rows = rows + excluded.rows WHERE rows + excluded.rows <= ?`,
		agentID, spaceID, day, rows, rows, limit, limit)
	if err := expectOne(res, err, agent.ErrReadLimit); err != nil {
		return err
	}
	return tx.Commit()
}
