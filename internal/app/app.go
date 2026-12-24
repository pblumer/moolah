// Package app moves a running program from "no data" or "locked" to "open".
// See ADR-0007 and ADR-0008.
package app

import (
	"context"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pblumer/moolah/internal/activity"
	"github.com/pblumer/moolah/internal/agent"
	"github.com/pblumer/moolah/internal/backup"
	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/export"
	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/goal"
	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/instance"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/storage/sqlite"
	"github.com/pblumer/moolah/internal/together"
	"github.com/pblumer/moolah/internal/unusual"
	"github.com/pblumer/moolah/internal/vault"
)

var (
	ErrNotConfirmed  = errors.New("the characters do not match the recovery key")
	ErrNoPreparation = errors.New("no passphrase was chosen yet")
	ErrWrongState    = errors.New("not possible in this state")
)

// confirmLength is how many characters of the recovery key must be repeated.
const confirmLength = 6

// App holds the data directory and, once open, its instance.
type App struct {
	dir  *instance.Dir
	open atomic.Pointer[opened]

	// mu allows one setup step or unlock attempt at a time. This also bounds
	// memory, because each derives a key from a passphrase.
	mu       sync.Mutex
	setup    identity.SetupToken
	attempts *identity.Limiter
	pending  *vault.Vault
	recovery string
}

type opened struct {
	instance  *instance.Instance
	identity  *identity.Service
	remote    *identity.Service
	spaces    *space.Service
	ledger    *ledger.Service
	budgets   *budget.Service
	recurring *recurring.Service
	exports   *export.Service
	forecasts *forecast.Service
	transfers *recurring.Transfers
	unusual   *unusual.Service
	goals     *goal.Service
	agents    *agent.Service
	together  *together.Service
	backups   *backup.Service
	activity  *activity.Service
	// stop ends what runs regularly and waits for that.
	stop func()
}

// New takes over a locked directory; Close releases it.
func New(dir *instance.Dir) *App { return &App{dir: dir, attempts: identity.NewLimiter()} }

// Close closes the instance and releases the directory. Requests must have
// ended before.
func (a *App) Close() error {
	err := a.dir.RemoveSetupLink()
	if o := a.open.Swap(nil); o != nil {
		o.stop()
		err = errors.Join(err, o.instance.Close())
	}
	return errors.Join(err, a.dir.Release())
}

// Identity returns nil until the instance is open.
func (a *App) Identity() *identity.Service {
	if o := a.open.Load(); o != nil {
		return o.identity
	}
	return nil
}

// RemoteIdentity is for requests from other devices. It returns nil until the
// instance is open.
func (a *App) RemoteIdentity() *identity.Service {
	if o := a.open.Load(); o != nil {
		return o.remote
	}
	return nil
}

// Agents returns nil until the instance is open.
func (a *App) Agents() *agent.Service {
	if o := a.open.Load(); o != nil {
		return o.agents
	}
	return nil
}

// Backups returns nil until the instance is open.
func (a *App) Backups() *backup.Service {
	if o := a.open.Load(); o != nil {
		return o.backups
	}
	return nil
}

// Activity returns nil until the instance is open.
func (a *App) Activity() *activity.Service {
	if o := a.open.Load(); o != nil {
		return o.activity
	}
	return nil
}

// Together returns nil until the instance is open.
func (a *App) Together() *together.Service {
	if o := a.open.Load(); o != nil {
		return o.together
	}
	return nil
}

// Spaces returns nil until the instance is open.
func (a *App) Spaces() *space.Service {
	if o := a.open.Load(); o != nil {
		return o.spaces
	}
	return nil
}

// Ledger returns nil until the instance is open.
func (a *App) Ledger() *ledger.Service {
	if o := a.open.Load(); o != nil {
		return o.ledger
	}
	return nil
}

// Budgets returns nil until the instance is open.
func (a *App) Budgets() *budget.Service {
	if o := a.open.Load(); o != nil {
		return o.budgets
	}
	return nil
}

// Recurring returns nil until the instance is open.
func (a *App) Recurring() *recurring.Service {
	if o := a.open.Load(); o != nil {
		return o.recurring
	}
	return nil
}

// Exports returns nil until the instance is open.
func (a *App) Exports() *export.Service {
	if o := a.open.Load(); o != nil {
		return o.exports
	}
	return nil
}

// Unusual returns nil until the instance is open.
func (a *App) Unusual() *unusual.Service {
	if o := a.open.Load(); o != nil {
		return o.unusual
	}
	return nil
}

// Goals returns nil until the instance is open.
func (a *App) Goals() *goal.Service {
	if o := a.open.Load(); o != nil {
		return o.goals
	}
	return nil
}

// Transfers returns nil until the instance is open.
func (a *App) Transfers() *recurring.Transfers {
	if o := a.open.Load(); o != nil {
		return o.transfers
	}
	return nil
}

// Forecasts returns nil until the instance is open.
func (a *App) Forecasts() *forecast.Service {
	if o := a.open.Load(); o != nil {
		return o.forecasts
	}
	return nil
}

// HasData reports whether an instance exists, open or not.
func (a *App) HasData() (bool, error) {
	if a.open.Load() != nil {
		return true, nil
	}
	return a.dir.IsSetUp()
}

// SetupToken returns a token for whoever started the program, or "" if there
// is nothing to set up, or only after unlocking.
func (a *App) SetupToken(ctx context.Context) (string, error) {
	if s := a.Identity(); s != nil {
		return s.BeginSetup(ctx)
	}
	exists, err := a.dir.IsSetUp()
	if exists || err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.setup.Begin(time.Now()), nil
}

func (a *App) limit() error {
	if wait := a.attempts.Take("", time.Now()); wait > 0 {
		return identity.RateError{Wait: wait}
	}
	return nil
}

// authorize checks the setup token. Only failures count as attempts, so that
// correcting the input does not block the owner.
func (a *App) authorize(token string) error {
	if a.setup.Check(token, time.Now()) {
		return nil
	}
	if err := a.limit(); err != nil {
		return err
	}
	return identity.ErrSetupToken
}

// Prepare chooses the passphrase and returns the recovery key. Nothing is
// stored yet. Preparing again replaces the previous recovery key.
func (a *App) Prepare(setupToken, passphrase string) (recoveryKey string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.authorize(setupToken); err != nil {
		return "", err
	}
	v, key, err := vault.New(passphrase)
	if err != nil {
		return "", err
	}
	a.pending, a.recovery = v, key
	a.setup.Extend(time.Now()) // writing down the key takes time
	return key, nil
}

// Finish creates the instance with its owner in one step and opens it.
func (a *App) Finish(ctx context.Context, setupToken, confirmation string, owner identity.Owner) (token string, p identity.Person, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.authorize(setupToken); err != nil {
		return "", p, err
	}
	if a.pending == nil {
		return "", p, ErrNoPreparation
	}
	if confirmation != Confirmation(a.recovery) {
		return "", p, ErrNotConfirmed
	}
	if err := owner.Validate(); err != nil { // before the slow part
		return "", p, err
	}
	// A browser that gives up must not interrupt this.
	ctx = context.WithoutCancel(ctx)
	err = a.dir.Setup(ctx, a.pending, func(store *sqlite.Store) (err error) {
		token, p, err = identity.NewService(store).AddOwner(ctx, owner)
		return err
	})
	if err != nil {
		return "", identity.Person{}, err
	}
	i, err := a.dir.OpenWith(ctx, a.pending)
	if err != nil {
		return "", identity.Person{}, err
	}
	a.publish(i)
	a.setup.End()
	a.pending, a.recovery = nil, ""
	_ = a.dir.RemoveSetupLink() // useless by now, and removed again at exit
	return token, p, nil
}

// Confirmation returns the part of a recovery key that has to be repeated.
func Confirmation(recoveryKey string) string {
	return recoveryKey[max(0, len(recoveryKey)-confirmLength):]
}

// Unlock opens an existing instance. If it has no owner yet, the result is a
// setup token: whoever knows the passphrase may create the owner.
func (a *App) Unlock(ctx context.Context, passphrase string) (setupToken string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.open.Load() != nil {
		return "", ErrWrongState
	}
	if exists, err := a.dir.IsSetUp(); err != nil {
		return "", err
	} else if !exists {
		return "", ErrWrongState
	}
	if err := a.limit(); err != nil {
		return "", err
	}
	// Opening may migrate, which must not stop when a browser gives up.
	ctx = context.WithoutCancel(ctx)
	i, err := a.dir.Open(ctx, passphrase)
	if err != nil {
		return "", err
	}
	a.attempts.Clear("")
	return a.publish(i).BeginSetup(ctx)
}

func (a *App) publish(i *instance.Instance) *identity.Service {
	s := identity.NewService(i.Store())
	spaces := space.NewService(i.Store())
	accounts := ledger.NewService(i.Store(), spaces)
	payments := recurring.NewService(i.Store(), accounts)
	budgets := budget.NewService(i.Store(), accounts, spaces, payments)
	transfers := recurring.NewTransfers(i.Store(), accounts)
	forecasts := forecast.NewService(accounts, budgets, spaces, i.Store(), transfers, i.Store(), i.Store())
	agents := agent.NewService(i.Store(), spaces, accounts)
	accounts.SetLimiter(agents)
	backups := backup.NewService(i.Store(), a.dir.Path(), writeBackup(i))
	ctx, cancel := context.WithCancel(context.Background())
	var running sync.WaitGroup
	running.Go(func() { backups.Run(ctx) })
	running.Go(func() { deleteExpired(ctx, accounts) })
	stop := func() { cancel(); running.Wait() }
	a.open.Store(&opened{i, s, s.Remote(), spaces, accounts, budgets, payments, export.NewService(i.Store(), accounts, budgets),
		forecasts, transfers, unusual.NewService(i.Store(), payments), goal.NewService(i.Store(), accounts, forecasts, payments, spaces),
		agents, together.NewService(i.Store(), spaces, accounts), backups, activity.NewService(i.Store()), stop})
	return s
}

// expiredEvery is how often the program looks for statement files whose time
// is over, first when the instance opens.
const expiredEvery = 15 * time.Minute

func deleteExpired(ctx context.Context, accounts *ledger.Service) {
	tick := time.NewTicker(expiredEvery)
	defer tick.Stop()
	for {
		if err := accounts.DeleteExpired(ctx); err != nil && ctx.Err() == nil {
			log.Print("statement files whose time is over were not deleted: ", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// writeBackup translates what the administrator should know about a failure.
func writeBackup(i *instance.Instance) func(context.Context, string) error {
	return func(ctx context.Context, path string) error {
		err := i.Backup(ctx, path)
		switch {
		case errors.Is(err, sqlite.ErrFull):
			return errors.Join(backup.ErrFull, err)
		case errors.Is(err, sqlite.ErrDamaged):
			return errors.Join(backup.ErrDamaged, err)
		}
		return err
	}
}

// CreateOwner creates the owner of an open instance that has none.
func (a *App) CreateOwner(ctx context.Context, setupToken string, owner identity.Owner) (string, identity.Person, error) {
	s := a.Identity()
	if s == nil {
		return "", identity.Person{}, ErrWrongState
	}
	token, p, err := s.CreateOwner(ctx, setupToken, owner)
	if err != nil {
		return "", identity.Person{}, err
	}
	_ = a.dir.RemoveSetupLink() // useless by now, and removed again at exit
	return token, p, nil
}

// WriteSetupLink stores the setup address in a private file; see instance.Dir.
func (a *App) WriteSetupLink(link string) (string, error) { return a.dir.WriteSetupLink(link) }
