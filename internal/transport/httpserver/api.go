package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"strconv"

	"github.com/pblumer/moolah/internal/activity"
	"github.com/pblumer/moolah/internal/agent"
	"github.com/pblumer/moolah/internal/app"
	"github.com/pblumer/moolah/internal/backup"
	"github.com/pblumer/moolah/internal/budget"
	"github.com/pblumer/moolah/internal/export"
	"github.com/pblumer/moolah/internal/forecast"
	"github.com/pblumer/moolah/internal/goal"
	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/importer"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/localmodel"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/pdftext"
	"github.com/pblumer/moolah/internal/recurring"
	"github.com/pblumer/moolah/internal/settings"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/storage/sqlite"
	"github.com/pblumer/moolah/internal/together"
	"github.com/pblumer/moolah/internal/unusual"
	"github.com/pblumer/moolah/internal/vault"
)

const maxJSONBytes = 16 << 10

// api serves /api/. Routes need a session unless registered with public.
type api struct {
	mux  *http.ServeMux
	app  *app.App
	door door
	// publicAddress is where other devices reach the instance, or empty.
	publicAddress string
	// agentAddress is for programs on this computer, at both doors the same.
	agentAddress string
	// All routes by access, for the test that compares them with a fixed list.
	publicRoutes, privateRoutes []string
	spaceRoutes                 map[string]space.Capability
	// uploads has room for one file at a time, which bounds memory. Both doors
	// share it.
	uploads chan struct{}
	// model asks the language models that spaces name (M5.7).
	model *localmodel.Client
}

type caller struct {
	person identity.Person
	token  string
	// identity is the service that authenticated the person.
	identity  *identity.Service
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
}

func newAPI(config Config, d door, uploads chan struct{}) *api {
	a := &api{mux: http.NewServeMux(), app: config.App, door: d, spaceRoutes: map[string]space.Capability{},
		uploads: uploads, model: localmodel.New(), agentAddress: "http://127.0.0.1:" + strconv.Itoa(config.port) + "/mcp"}
	if config.Remote != nil {
		a.publicAddress = config.Remote.Address.String()
	}
	a.public("GET /api/v1/session", a.state)
	a.public("POST /api/v1/session", a.signIn)
	a.public("GET /api/v1/currencies", a.currencies)
	a.onComputer("POST /api/v1/setup/prepare", a.prepare)
	a.onComputer("POST /api/v1/setup/finish", a.finish)
	a.onComputer("POST /api/v1/unlock", a.unlock)
	a.onComputer("POST /api/v1/owner", a.createOwner)
	a.public("POST /api/v1/invitation", a.offer)
	a.public("POST /api/v1/invitation/person", a.joinAsNew)
	a.private("POST /api/v1/invitation/membership", a.join)
	a.private("GET /api/v1/settings", a.settings)
	a.private("PUT /api/v1/settings", a.saveSettings)
	a.private("PUT /api/v1/appearance", a.saveAppearance)
	a.private("PUT /api/v1/password", a.changePassword)
	a.private("GET /api/v1/sessions", a.listSessions)
	a.private("POST /api/v1/sessions/{session}/ending", a.endOneSession)
	a.private("GET /api/v1/activity", a.ownActivity)
	// These are for the administrator; the service checks it.
	a.private("PUT /api/v1/defaults", a.saveDefaults)
	a.private("GET /api/v1/people", a.listPeople)
	a.private("POST /api/v1/people/{person}/blocking", a.decidePerson((*identity.Service).Block))
	a.private("POST /api/v1/people/{person}/unblocking", a.decidePerson((*identity.Service).Unblock))
	a.private("POST /api/v1/people/{person}/administration", a.decidePerson((*identity.Service).HandOver))
	a.private("GET /api/v1/backups", a.getBackups)
	a.private("PUT /api/v1/backups", a.onlyOnComputer(a.saveBackups))
	a.private("POST /api/v1/backups", a.onlyOnComputer(a.startBackup))
	a.private("GET /api/v1/together/{month}", a.getTogether)
	a.private("PUT /api/v1/together", a.saveTogether)
	a.private("GET /api/v1/spaces", a.listSpaces)
	a.private("POST /api/v1/spaces", a.createSpace)
	a.space("GET /api/v1/spaces/{space}", space.View, a.getSpace)
	a.space("PUT /api/v1/spaces/{space}", space.Manage, a.updateSpace)
	a.space("GET /api/v1/spaces/{space}/activity", space.Manage, a.spaceActivity)
	a.space("GET /api/v1/spaces/{space}/members", space.View, a.listMembers)
	a.space("PUT /api/v1/spaces/{space}/members/{member}", space.Manage, a.changeRole)
	a.space("POST /api/v1/spaces/{space}/members/{member}/removal", space.Manage, a.removeMember)
	a.space("POST /api/v1/spaces/{space}/leaving", space.View, a.leaveSpace)
	a.space("GET /api/v1/spaces/{space}/invitations", space.Manage, a.listInvitations)
	a.space("POST /api/v1/spaces/{space}/invitations", space.Manage, a.invite)
	a.space("POST /api/v1/spaces/{space}/invitations/{invitation}/withdrawal", space.Manage, a.withdrawInvitation)
	a.space("GET /api/v1/spaces/{space}/accounts", space.View, a.listAccounts)
	a.space("POST /api/v1/spaces/{space}/accounts", space.Post, a.createAccount)
	// These two also serve categories.
	a.space("PUT /api/v1/spaces/{space}/accounts/{account}", space.Post, a.updateAccount)
	a.space("PUT /api/v1/spaces/{space}/accounts/{account}/state", space.Post, a.setAccountState)
	a.space("GET /api/v1/spaces/{space}/categories", space.View, a.listCategories)
	a.space("POST /api/v1/spaces/{space}/categories", space.Post, a.createCategory)
	a.space("POST /api/v1/spaces/{space}/categories/starter", space.Post, a.addStarterCategories)
	a.space("GET /api/v1/spaces/{space}/accounts/{account}/transactions", space.View, a.listTransactions)
	a.space("POST /api/v1/spaces/{space}/transactions", space.Post, a.recordTransaction)
	a.space("GET /api/v1/spaces/{space}/transactions/{transaction}", space.View, a.getTransaction)
	a.space("PUT /api/v1/spaces/{space}/transactions/{transaction}", space.Post, a.correctTransaction)
	a.space("POST /api/v1/spaces/{space}/transactions/{transaction}/deletion", space.Post, a.deleteTransaction)
	a.space("PUT /api/v1/spaces/{space}/transactions/{transaction}/labels", space.Post, a.setLabels)
	a.space("GET /api/v1/spaces/{space}/labels", space.View, a.listLabels)
	a.space("GET /api/v1/spaces/{space}/search", space.View, a.search)
	a.space("GET /api/v1/spaces/{space}/transactions/{transaction}/candidates", space.Post, a.listCandidates)
	a.space("PUT /api/v1/spaces/{space}/transactions/{transaction}/link", space.Post, a.linkMovement)
	a.space("POST /api/v1/spaces/{space}/transactions/{transaction}/unlinking", space.Post, a.unlinkMovement)
	a.space("GET /api/v1/spaces/{space}/rules", space.View, a.listRules)
	a.space("POST /api/v1/spaces/{space}/rules", space.Post, a.addRule)
	a.space("PUT /api/v1/spaces/{space}/rules", space.Post, a.orderRules)
	a.space("PUT /api/v1/spaces/{space}/rules/{rule}", space.Post, a.changeRule)
	a.space("POST /api/v1/spaces/{space}/rules/{rule}/deletion", space.Post, a.deleteRule)
	a.space("GET /api/v1/spaces/{space}/inbox", space.View, a.getInbox)
	a.space("POST /api/v1/spaces/{space}/inbox", space.Post, a.categorize)
	a.space("POST /api/v1/spaces/{space}/inbox/{transaction}/model", space.Post, a.askModel)
	a.space("GET /api/v1/spaces/{space}/proposals", space.Post, a.listProposals)
	a.space("POST /api/v1/spaces/{space}/proposals/{proposal}/approval", space.Post, a.approveProposal)
	a.space("POST /api/v1/spaces/{space}/proposals/{proposal}/refusal", space.Post, a.refuseProposal)
	a.space("POST /api/v1/spaces/{space}/imports/{import}/suggestions", space.Prepare, a.acceptSuggestions)
	a.space("GET /api/v1/spaces/{space}/months/{month}", space.View, a.getMonth)
	a.space("GET /api/v1/spaces/{space}/worth", space.View, a.getWorth)
	a.space("GET /api/v1/spaces/{space}/worth/history", space.View, a.getWorthHistory)
	a.space("GET /api/v1/spaces/{space}/rates", space.View, a.listRates)
	a.space("POST /api/v1/spaces/{space}/rates", space.Post, a.addRate)
	a.space("PUT /api/v1/spaces/{space}/rates/{rate}", space.Post, a.correctRate)
	a.space("POST /api/v1/spaces/{space}/rates/{rate}/deletion", space.Post, a.deleteRate)
	a.space("GET /api/v1/spaces/{space}/imports", space.View, a.listImports)
	a.space("POST /api/v1/spaces/{space}/imports", space.Prepare, a.prepareImport)
	a.space("POST /api/v1/spaces/{space}/imports/columns", space.Prepare, a.previewColumns)
	a.space("GET /api/v1/spaces/{space}/imports/{import}", space.View, a.getImport)
	a.space("GET /api/v1/spaces/{space}/imports/{import}/rows", space.View, a.listImportRows)
	a.space("GET /api/v1/spaces/{space}/imports/{import}/reconciliation", space.View, a.reconcileImport)
	a.space("PUT /api/v1/spaces/{space}/imports/{import}/rows", space.Prepare, a.chooseImportRows)
	a.space("POST /api/v1/spaces/{space}/imports/{import}/deletion", space.Prepare, a.discardImport)
	a.space("POST /api/v1/spaces/{space}/imports/{import}/booking", space.Post, a.bookImport)
	a.space("POST /api/v1/spaces/{space}/imports/{import}/undoing", space.Post, a.undoImport)
	a.space("GET /api/v1/spaces/{space}/imports/{import}/original", space.Post, a.getOriginal)
	a.space("POST /api/v1/spaces/{space}/imports/{import}/original/deletion", space.Post, a.deleteOriginal)
	a.space("POST /api/v1/spaces/{space}/originals/deletion", space.Manage, a.deleteOriginals)
	a.space("GET /api/v1/spaces/{space}/budgets", space.View, a.listBudgets)
	a.space("POST /api/v1/spaces/{space}/budgets", space.Prepare, a.startBudget)
	a.space("POST /api/v1/spaces/{space}/budget-proposal", space.Prepare, a.propose)
	a.space("POST /api/v1/spaces/{space}/budget-proposal/draft", space.Prepare, a.startProposed)
	a.space("POST /api/v1/spaces/{space}/forecast", space.View, a.forecast)
	// These are for one revision of a budget.
	a.space("GET /api/v1/spaces/{space}/budgets/{budget}", space.View, a.getBudget)
	a.space("PUT /api/v1/spaces/{space}/budgets/{budget}", space.Prepare, a.saveBudget)
	a.space("POST /api/v1/spaces/{space}/budgets/{budget}/deletion", space.Prepare, a.discardBudget)
	a.space("POST /api/v1/spaces/{space}/budgets/{budget}/adoption", space.Post, a.adoptBudget)
	a.space("GET /api/v1/spaces/{space}/budgets/{budget}/comparison/{until}", space.View, a.compareBudget)
	a.space("POST /api/v1/spaces/{space}/budgets/{budget}/export", space.Post, a.exportBudget)
	a.space("POST /api/v1/spaces/{space}/transactions/export", space.Post, a.exportTransactions)
	a.space("GET /api/v1/spaces/{space}/recurring", space.View, a.getRecurring)
	a.space("POST /api/v1/spaces/{space}/recurring", space.Post, a.addRecurring)
	a.space("PUT /api/v1/spaces/{space}/recurring/{recurring}", space.Post, a.changeRecurring)
	a.space("POST /api/v1/spaces/{space}/recurring/{recurring}/deletion", space.Post, a.deleteRecurring)
	a.space("GET /api/v1/spaces/{space}/reserves", space.View, a.reserves)
	a.space("GET /api/v1/spaces/{space}/unusual", space.View, a.getUnusual)
	a.space("POST /api/v1/spaces/{space}/unusual/fine", space.Post, a.setFine)
	a.space("GET /api/v1/spaces/{space}/transfers", space.View, a.getTransfers)
	a.space("POST /api/v1/spaces/{space}/transfers", space.Post, a.addTransfer)
	a.space("PUT /api/v1/spaces/{space}/transfers/{transfer}", space.Post, a.changeTransfer)
	a.space("POST /api/v1/spaces/{space}/transfers/{transfer}/deletion", space.Post, a.deleteTransfer)
	a.space("PUT /api/v1/spaces/{space}/accounts/{account}/limit", space.Post, a.setLimit)
	a.space("POST /api/v1/spaces/{space}/balances", space.View, a.balances)
	a.space("GET /api/v1/spaces/{space}/scenarios", space.View, a.getScenarios)
	a.space("POST /api/v1/spaces/{space}/scenarios", space.Prepare, a.addScenario)
	a.space("PUT /api/v1/spaces/{space}/scenarios/{scenario}", space.Prepare, a.changeScenario)
	a.space("POST /api/v1/spaces/{space}/scenarios/{scenario}/deletion", space.Prepare, a.deleteScenario)
	a.space("POST /api/v1/spaces/{space}/scenarios/{scenario}/comparison", space.View, a.compareScenario)
	a.space("POST /api/v1/spaces/{space}/scenarios/{scenario}/draft", space.Prepare, a.draftScenario)
	a.space("GET /api/v1/spaces/{space}/goals", space.View, a.getGoals)
	a.space("POST /api/v1/spaces/{space}/goals", space.Post, a.addGoal)
	a.space("PUT /api/v1/spaces/{space}/goals/{goal}", space.Post, a.changeGoal)
	a.space("POST /api/v1/spaces/{space}/goals/{goal}/deletion", space.Post, a.deleteGoal)
	a.space("GET /api/v1/spaces/{space}/trend", space.View, a.getTrend)
	a.space("GET /api/v1/spaces/{space}/kept-forecasts", space.View, a.getKept)
	a.space("POST /api/v1/spaces/{space}/kept-forecasts", space.Post, a.keep)
	a.space("POST /api/v1/spaces/{space}/kept-forecasts/{kept}/comparison", space.View, a.checkKept)
	a.space("POST /api/v1/spaces/{space}/kept-forecasts/{kept}/deletion", space.Post, a.forget)
	a.private("GET /api/v1/agents", a.listAgents)
	a.private("POST /api/v1/agents", a.createAgent)
	a.private("PUT /api/v1/agents/{agent}", a.changeAgent)
	a.private("POST /api/v1/agents/{agent}/renewal", a.renewAgent)
	a.private("POST /api/v1/agents/{agent}/revocation", a.revokeAgent)
	a.private("DELETE /api/v1/session", a.signOut)
	a.private("DELETE /api/v1/sessions", a.signOutEverywhere)
	// Anything unknown: do not tell strangers which routes exist.
	a.private("/api/", func(w http.ResponseWriter, _ *http.Request, _ caller) {
		fail(w, http.StatusNotFound, "not_found")
	})
	return a
}

func (a *api) public(pattern string, h http.HandlerFunc) {
	a.publicRoutes = append(a.publicRoutes, pattern)
	a.mux.HandleFunc(pattern, h)
}

// onComputer registers a public route that exists only at the local door: the
// passphrase and the setup never cross the network.
func (a *api) onComputer(pattern string, h http.HandlerFunc) {
	if a.door.remote() {
		h = func(w http.ResponseWriter, _ *http.Request) { fail(w, http.StatusForbidden, "only_on_computer") }
	}
	a.public(pattern, h)
}

func (a *api) private(pattern string, h func(http.ResponseWriter, *http.Request, caller)) {
	a.privateRoutes = append(a.privateRoutes, pattern)
	a.signedIn(pattern, h)
}

// onlyOnComputer refuses what a signed-in person can do only at the local door.
func (a *api) onlyOnComputer(h func(http.ResponseWriter, *http.Request, caller)) func(http.ResponseWriter, *http.Request, caller) {
	if !a.door.remote() {
		return h
	}
	return func(w http.ResponseWriter, _ *http.Request, _ caller) {
		fail(w, http.StatusForbidden, "only_on_computer")
	}
}

func (a *api) signedIn(pattern string, h func(http.ResponseWriter, *http.Request, caller)) {
	a.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		c, err := a.caller(r)
		if err != nil {
			a.fail(w, err)
			return
		}
		h(w, r, c)
	})
}

// space registers a route below /api/v1/spaces/{space}. The handler runs only
// if the person has the capability there, and gets the proof of it.
func (a *api) space(pattern string, needs space.Capability, h func(http.ResponseWriter, *http.Request, caller, space.Scope)) {
	a.spaceRoutes[pattern] = needs
	a.signedIn(pattern, func(w http.ResponseWriter, r *http.Request, c caller) {
		scope, err := c.spaces.Authorize(r.Context(), c.person.ID, r.PathValue("space"), needs)
		if err != nil {
			a.fail(w, err)
			return
		}
		h(w, r, c, scope)
	})
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		// Browsers always send Origin with these, and other sites cannot fake it.
		if !a.door.origins[r.Header.Get("Origin")] {
			fail(w, http.StatusForbidden, "foreign_origin")
			return
		}
	}
	a.mux.ServeHTTP(w, r)
}

// identity is the service for this door, or nil until the instance is open.
func (a *api) identity() *identity.Service {
	if a.door.remote() {
		return a.app.RemoteIdentity()
	}
	return a.app.Identity()
}

func (a *api) caller(r *http.Request) (caller, error) {
	service := a.identity()
	if service == nil {
		return caller{}, identity.ErrNoSession
	}
	token := a.door.token(r)
	p, err := service.Authenticate(r.Context(), token)
	return a.services(p, token), err
}

// services are those of the open instance, on behalf of a person.
func (a *api) services(p identity.Person, token string) caller {
	return caller{p, token, a.identity(), a.app.Spaces(), a.app.Ledger(), a.app.Budgets(), a.app.Recurring(), a.app.Exports(),
		a.app.Forecasts(), a.app.Transfers(), a.app.Unusual(), a.app.Goals(), a.app.Agents(), a.app.Together(), a.app.Backups(), a.app.Activity()}
}

type personView struct {
	ID        string `json:"id"`
	LoginName string `json:"login_name"`
	Locale    string `json:"locale"`
	settings.Appearance
	Administrator bool `json:"administrator"`
}

type stateView struct {
	// State is no_data, locked, needs_owner, signed_out or signed_in, and
	// closed at the remote door instead of the first three.
	State  string      `json:"state"`
	Person *personView `json:"person,omitempty"`
	// SetupToken is given to whoever unlocked an instance without owner.
	SetupToken string `json:"setup_token,omitempty"`
}

func signedInView(p identity.Person) stateView {
	return stateView{State: "signed_in", Person: &personView{p.ID, p.LoginName, p.Locale, p.Appearance, p.Administrator}}
}

// state tells the page what to show. It is public and reveals nothing else.
func (a *api) state(w http.ResponseWriter, r *http.Request) {
	if a.identity() == nil {
		if a.door.remote() {
			reply(w, http.StatusOK, stateView{State: "closed"})
			return
		}
		exists, err := a.app.HasData()
		switch {
		case err != nil:
			a.fail(w, err)
		case exists:
			reply(w, http.StatusOK, stateView{State: "locked"})
		default:
			reply(w, http.StatusOK, stateView{State: "no_data"})
		}
		return
	}
	c, err := a.caller(r)
	if err == nil {
		reply(w, http.StatusOK, signedInView(c.person))
		return
	}
	if !errors.Is(err, identity.ErrNoSession) {
		a.fail(w, err)
		return
	}
	needsOwner, err := a.identity().NeedsOwner(r.Context())
	switch {
	case err != nil:
		a.fail(w, err)
	case needsOwner && a.door.remote():
		reply(w, http.StatusOK, stateView{State: "closed"})
	case needsOwner:
		reply(w, http.StatusOK, stateView{State: "needs_owner"})
	default:
		reply(w, http.StatusOK, stateView{State: "signed_out"})
	}
}

func (a *api) signIn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		LoginName string `json:"login_name"`
		Password  string `json:"password"`
	}
	if !a.read(w, r, &in) {
		return
	}
	service := a.identity()
	if service == nil {
		a.fail(w, app.ErrWrongState)
		return
	}
	token, p, err := service.SignIn(r.Context(), in.LoginName, in.Password, a.door.token(r), device(r))
	if err != nil {
		a.fail(w, err)
		return
	}
	http.SetCookie(w, a.door.cookie(token))
	reply(w, http.StatusOK, signedInView(p))
}

// ownerInput is shared by the two ways to create the owner.
type ownerInput struct {
	SetupToken string `json:"setup_token"`
	personInput
}

type personInput struct {
	LoginName string            `json:"login_name"`
	Password  string            `json:"password"`
	Settings  settings.Settings `json:"settings"`
}

func (in personInput) owner(r *http.Request) identity.Owner {
	return identity.Owner{LoginName: in.LoginName, Password: in.Password, Settings: in.Settings, Device: device(r)}
}

func (a *api) createOwner(w http.ResponseWriter, r *http.Request) {
	var in ownerInput
	if !a.read(w, r, &in) {
		return
	}
	token, p, err := a.app.CreateOwner(r.Context(), in.SetupToken, in.owner(r))
	a.welcome(w, token, p, err)
}

func (a *api) prepare(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SetupToken string `json:"setup_token"`
		Passphrase string `json:"passphrase"`
	}
	if !a.read(w, r, &in) {
		return
	}
	key, err := a.app.Prepare(in.SetupToken, in.Passphrase)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, map[string]string{"recovery_key": key})
}

func (a *api) finish(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ownerInput
		Confirmation string `json:"confirmation"`
	}
	if !a.read(w, r, &in) {
		return
	}
	token, p, err := a.app.Finish(r.Context(), in.SetupToken, in.Confirmation, in.owner(r))
	a.welcome(w, token, p, err)
}

func (a *api) welcome(w http.ResponseWriter, token string, p identity.Person, err error) {
	if err != nil {
		a.fail(w, err)
		return
	}
	http.SetCookie(w, a.door.cookie(token))
	reply(w, http.StatusCreated, signedInView(p))
}

func (a *api) unlock(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Passphrase string `json:"passphrase"`
	}
	if !a.read(w, r, &in) {
		return
	}
	setupToken, err := a.app.Unlock(r.Context(), in.Passphrase)
	if err != nil {
		a.fail(w, err)
		return
	}
	if setupToken != "" {
		reply(w, http.StatusOK, stateView{State: "needs_owner", SetupToken: setupToken})
		return
	}
	a.state(w, r) // an earlier session may still be valid
}

func (a *api) currencies(w http.ResponseWriter, _ *http.Request) {
	reply(w, http.StatusOK, money.Currencies())
}

func (a *api) settings(w http.ResponseWriter, r *http.Request, c caller) {
	current, err := c.identity.Settings(r.Context(), c.person)
	if err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, current)
}

func (a *api) saveAppearance(w http.ResponseWriter, r *http.Request, c caller) {
	var in settings.Appearance
	if !a.read(w, r, &in) {
		return
	}
	if err := c.identity.SaveAppearance(r.Context(), c.person, in); err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, in)
}

func (a *api) saveSettings(w http.ResponseWriter, r *http.Request, c caller) {
	var in settings.Personal
	if !a.read(w, r, &in) {
		return
	}
	if err := c.identity.SaveSettings(r.Context(), c.person, in); err != nil {
		a.fail(w, err)
		return
	}
	reply(w, http.StatusOK, in)
}

func (a *api) signOut(w http.ResponseWriter, r *http.Request, c caller) {
	a.endSession(w, r, c, false)
}

func (a *api) signOutEverywhere(w http.ResponseWriter, r *http.Request, c caller) {
	a.endSession(w, r, c, true)
}

func (a *api) endSession(w http.ResponseWriter, r *http.Request, c caller, everywhere bool) {
	if err := c.identity.SignOut(r.Context(), c.person, c.token, everywhere); err != nil {
		a.fail(w, err)
		return
	}
	ended := a.door.cookie("")
	ended.MaxAge = -1
	http.SetCookie(w, ended)
	w.WriteHeader(http.StatusNoContent)
}

// read decodes exactly one JSON object with known fields.
func (a *api) read(w http.ResponseWriter, r *http.Request, target any) bool {
	return a.readUpTo(w, r, target, maxJSONBytes)
}

func (a *api) readUpTo(w http.ResponseWriter, r *http.Request, target any, limit int64) bool {
	if t, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || t != "application/json" {
		fail(w, http.StatusUnsupportedMediaType, "json_required")
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	err := d.Decode(target)
	if err == nil {
		if _, next := d.Token(); !errors.Is(next, io.EOF) {
			err = errors.New("more than one value")
		}
	}
	var size *http.MaxBytesError
	if errors.As(err, &size) && limit > maxJSONBytes {
		fail(w, http.StatusRequestEntityTooLarge, "file_too_large")
		return false
	}
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request")
		return false
	}
	return true
}

func (a *api) fail(w http.ResponseWriter, err error) {
	var rate identity.RateError
	var version importer.VersionError
	var parts ledger.PartsError
	var undo ledger.UndoError
	var twice budget.TwiceError
	var closed budget.ClosedError
	var letters pdftext.UnknownError
	var refusal ledger.Refusal
	switch {
	case errors.As(err, &refusal):
		failWith(w, http.StatusForbidden, "beyond_grant", map[string]any{"reason": refusal.Reason})
	case errors.As(err, &parts):
		failWith(w, http.StatusConflict, "import_account_unclear", map[string]any{"accounts": parts.Parts})
	case errors.As(err, &undo):
		failWith(w, http.StatusConflict, "import_changed_since", map[string]any{"transactions": undo.TransactionIDs})
	case errors.As(err, &twice):
		failWith(w, http.StatusUnprocessableEntity, "budget_category_twice", map[string]any{"category": twice.CategoryID})
	case errors.As(err, &closed):
		failWith(w, http.StatusConflict, "budget_category_closed", map[string]any{"categories": closed.CategoryIDs})
	case errors.Is(err, budget.ErrNotFound):
		fail(w, http.StatusNotFound, "budget_not_found")
	case errors.Is(err, budget.ErrMonth):
		fail(w, http.StatusUnprocessableEntity, "budget_month_invalid")
	case errors.Is(err, budget.ErrOutside):
		fail(w, http.StatusUnprocessableEntity, "budget_month_outside")
	case errors.Is(err, budget.ErrOverlap):
		fail(w, http.StatusConflict, "budget_overlaps")
	case errors.Is(err, budget.ErrDraft):
		fail(w, http.StatusConflict, "budget_has_draft")
	case errors.Is(err, budget.ErrState):
		fail(w, http.StatusConflict, "budget_not_draft")
	case errors.Is(err, budget.ErrLines):
		fail(w, http.StatusUnprocessableEntity, "budget_lines_invalid")
	case errors.Is(err, budget.ErrEmpty):
		fail(w, http.StatusConflict, "budget_empty")
	case errors.Is(err, budget.ErrCurrency):
		fail(w, http.StatusConflict, "budget_other_currency")
	case errors.Is(err, budget.ErrHistory):
		fail(w, http.StatusConflict, "budget_no_history")
	case errors.Is(err, budget.ErrSettings):
		fail(w, http.StatusUnprocessableEntity, "budget_settings_invalid")
	case errors.Is(err, budget.ErrChanged):
		fail(w, http.StatusConflict, "budget_proposal_changed")
	case errors.Is(err, forecast.ErrSettings):
		fail(w, http.StatusUnprocessableEntity, "forecast_settings_invalid")
	case errors.Is(err, export.ErrNothing):
		fail(w, http.StatusConflict, "export_empty")
	case errors.Is(err, recurring.ErrNotFound):
		fail(w, http.StatusNotFound, "recurring_not_found")
	case errors.Is(err, recurring.ErrInvalid):
		fail(w, http.StatusUnprocessableEntity, "recurring_invalid")
	case errors.Is(err, unusual.ErrNotFound):
		fail(w, http.StatusNotFound, "unusual_not_found")
	case errors.Is(err, recurring.ErrTransferNotFound):
		fail(w, http.StatusNotFound, "transfer_not_found")
	case errors.Is(err, recurring.ErrTransferInvalid):
		fail(w, http.StatusUnprocessableEntity, "transfer_invalid")
	case errors.Is(err, goal.ErrNotFound):
		fail(w, http.StatusNotFound, "goal_not_found")
	case errors.Is(err, goal.ErrInvalid):
		fail(w, http.StatusUnprocessableEntity, "goal_invalid")
	case errors.Is(err, goal.ErrTaken):
		fail(w, http.StatusConflict, "goal_account_taken")
	case errors.Is(err, forecast.ErrKeptNotFound):
		fail(w, http.StatusNotFound, "kept_forecast_not_found")
	case errors.Is(err, forecast.ErrKeptInvalid):
		fail(w, http.StatusUnprocessableEntity, "kept_forecast_invalid")
	case errors.Is(err, forecast.ErrKeptFull):
		fail(w, http.StatusConflict, "kept_forecasts_full")
	case errors.Is(err, forecast.ErrScenarioNotFound):
		fail(w, http.StatusNotFound, "scenario_not_found")
	case errors.Is(err, forecast.ErrScenarioInvalid):
		fail(w, http.StatusUnprocessableEntity, "scenario_invalid")
	case errors.Is(err, forecast.ErrNoBudget):
		fail(w, http.StatusConflict, "scenario_no_budget")
	case errors.Is(err, forecast.ErrLimit):
		fail(w, http.StatusUnprocessableEntity, "limit_invalid")
	case errors.As(err, &version):
		failWith(w, http.StatusUnprocessableEntity, "file_version", map[string]any{"version": version.Name})
	case errors.Is(err, pdftext.ErrPassword):
		fail(w, http.StatusUnprocessableEntity, "pdf_password")
	case errors.Is(err, pdftext.ErrNoText):
		fail(w, http.StatusUnprocessableEntity, "pdf_no_text")
	case errors.Is(err, pdftext.ErrDamaged), errors.Is(err, pdftext.ErrLimit), errors.Is(err, pdftext.ErrPages), errors.As(err, &letters):
		fail(w, http.StatusUnprocessableEntity, "pdf_unreadable")
	case errors.Is(err, importer.ErrLayout):
		fail(w, http.StatusUnprocessableEntity, "pdf_layout")
	case errors.Is(err, importer.ErrTotals):
		fail(w, http.StatusUnprocessableEntity, "pdf_totals")
	case errors.Is(err, importer.ErrTooLarge):
		fail(w, http.StatusRequestEntityTooLarge, "file_too_large")
	case errors.Is(err, importer.ErrRows):
		fail(w, http.StatusUnprocessableEntity, "file_rows")
	case errors.Is(err, importer.ErrFormat):
		fail(w, http.StatusUnprocessableEntity, "file_format")
	case errors.Is(err, importer.ErrDamaged):
		fail(w, http.StatusUnprocessableEntity, "file_damaged")
	case errors.Is(err, importer.ErrEmpty):
		fail(w, http.StatusUnprocessableEntity, "file_empty")
	case errors.Is(err, importer.ErrProfile), errors.Is(err, ledger.ErrMapping):
		fail(w, http.StatusUnprocessableEntity, "mapping_invalid")
	case errors.Is(err, importer.ErrColumns):
		fail(w, http.StatusUnprocessableEntity, "mapping_columns")
	case errors.Is(err, importer.ErrDates):
		fail(w, http.StatusUnprocessableEntity, "mapping_dates")
	case errors.Is(err, importer.ErrDecimals):
		fail(w, http.StatusUnprocessableEntity, "mapping_decimal")
	case errors.Is(err, importer.ErrDirection):
		fail(w, http.StatusUnprocessableEntity, "mapping_direction")
	case errors.Is(err, ledger.ErrNoOriginal):
		fail(w, http.StatusNotFound, "original_not_kept")
	case errors.Is(err, ledger.ErrImport):
		fail(w, http.StatusNotFound, "import_not_found")
	case errors.Is(err, ledger.ErrImportState):
		fail(w, http.StatusConflict, "import_state")
	case errors.Is(err, ledger.ErrStatementFor):
		fail(w, http.StatusUnprocessableEntity, "import_currency")
	case errors.Is(err, ledger.ErrPart):
		fail(w, http.StatusUnprocessableEntity, "import_account_unknown")
	case errors.Is(err, ledger.ErrChoice):
		fail(w, http.StatusUnprocessableEntity, "import_choice_invalid")
	case errors.Is(err, ledger.ErrUndecided):
		fail(w, http.StatusConflict, "import_undecided")
	case errors.Is(err, backup.ErrInvalid):
		fail(w, http.StatusUnprocessableEntity, "backup_invalid")
	case errors.Is(err, backup.ErrPath):
		fail(w, http.StatusUnprocessableEntity, "backup_folder_path")
	case errors.Is(err, backup.ErrInside):
		fail(w, http.StatusUnprocessableEntity, "backup_folder_inside")
	case errors.Is(err, backup.ErrMissing):
		fail(w, http.StatusUnprocessableEntity, "backup_folder_missing")
	case errors.Is(err, backup.ErrRefused):
		fail(w, http.StatusUnprocessableEntity, "backup_folder_refused")
	case errors.Is(err, backup.ErrRunning):
		fail(w, http.StatusConflict, "backup_running")
	case errors.Is(err, backup.ErrNoPlan):
		fail(w, http.StatusConflict, "backup_no_folder")
	case errors.Is(err, context.DeadlineExceeded):
		fail(w, http.StatusServiceUnavailable, "too_slow")
	case errors.As(err, &rate):
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(rate.Wait.Seconds()))))
		fail(w, http.StatusTooManyRequests, "too_many_attempts")
	case errors.Is(err, identity.ErrNoSession):
		fail(w, http.StatusUnauthorized, "not_signed_in")
	case errors.Is(err, identity.ErrCredentials):
		fail(w, http.StatusUnauthorized, "wrong_credentials")
	case errors.Is(err, identity.ErrBlocked):
		fail(w, http.StatusForbidden, "person_blocked")
	case errors.Is(err, identity.ErrCurrentPassword):
		fail(w, http.StatusUnprocessableEntity, "current_password_wrong")
	case errors.Is(err, identity.ErrNotAdministrator):
		fail(w, http.StatusForbidden, "administrator_only")
	case errors.Is(err, identity.ErrPerson):
		fail(w, http.StatusConflict, "person_not_possible")
	case errors.Is(err, identity.ErrUnknownSession):
		fail(w, http.StatusNotFound, "session_not_found")
	case errors.Is(err, identity.ErrSetupToken), errors.Is(err, identity.ErrOwnerExists):
		fail(w, http.StatusForbidden, "setup_link_invalid")
	case errors.Is(err, identity.ErrLoginName):
		fail(w, http.StatusUnprocessableEntity, "login_name_invalid")
	case errors.Is(err, identity.ErrNameTaken):
		fail(w, http.StatusConflict, "login_name_taken")
	case errors.Is(err, identity.ErrPasswordLength):
		fail(w, http.StatusUnprocessableEntity, "password_length")
	case errors.Is(err, vault.ErrWeakPassphrase):
		fail(w, http.StatusUnprocessableEntity, "passphrase_length")
	case errors.Is(err, settings.ErrInvalid):
		fail(w, http.StatusUnprocessableEntity, "settings_invalid")
	case errors.Is(err, app.ErrNotConfirmed):
		fail(w, http.StatusUnprocessableEntity, "recovery_key_mismatch")
	case errors.Is(err, vault.ErrWrongSecret):
		fail(w, http.StatusUnauthorized, "wrong_passphrase")
	case errors.Is(err, app.ErrWrongState), errors.Is(err, app.ErrNoPreparation):
		fail(w, http.StatusConflict, "wrong_state")
	case errors.Is(err, agent.ErrNotFound):
		fail(w, http.StatusNotFound, "agent_not_found")
	case errors.Is(err, agent.ErrInvalid):
		fail(w, http.StatusUnprocessableEntity, "agent_invalid")
	case errors.Is(err, agent.ErrRevoked):
		fail(w, http.StatusConflict, "agent_revoked")
	case errors.Is(err, agent.ErrConflict):
		fail(w, http.StatusConflict, "changed_meanwhile")
	case errors.Is(err, space.ErrNotFound):
		fail(w, http.StatusNotFound, "space_not_found")
	case errors.Is(err, space.ErrForbidden):
		fail(w, http.StatusForbidden, "role_insufficient")
	case errors.Is(err, activity.ErrCursor):
		fail(w, http.StatusNotFound, "activity_not_found")
	case errors.Is(err, together.ErrInvalid):
		fail(w, http.StatusUnprocessableEntity, "together_invalid")
	case errors.Is(err, space.ErrInvitation):
		fail(w, http.StatusNotFound, "invitation_invalid")
	case errors.Is(err, space.ErrAlreadyMember):
		fail(w, http.StatusConflict, "already_member")
	case errors.Is(err, space.ErrNoMember):
		fail(w, http.StatusNotFound, "member_not_found")
	case errors.Is(err, space.ErrLastOwner):
		fail(w, http.StatusConflict, "last_owner")
	case errors.Is(err, space.ErrMember):
		fail(w, http.StatusUnprocessableEntity, "member_not_possible")
	case errors.Is(err, space.ErrInvalid):
		fail(w, http.StatusUnprocessableEntity, "space_invalid")
	case errors.Is(err, ledger.ErrNotInInbox):
		fail(w, http.StatusConflict, "not_in_inbox")
	case errors.Is(err, space.ErrModel):
		fail(w, http.StatusUnprocessableEntity, "model_invalid")
	case errors.Is(err, ledger.ErrNotFound):
		fail(w, http.StatusNotFound, "transaction_not_found")
	case errors.Is(err, ledger.ErrAccount):
		fail(w, http.StatusNotFound, "account_not_found")
	case errors.Is(err, ledger.ErrDetails), errors.Is(err, ledger.ErrParent):
		fail(w, http.StatusUnprocessableEntity, "account_invalid")
	case errors.Is(err, ledger.ErrTransaction):
		fail(w, http.StatusUnprocessableEntity, "transaction_invalid")
	case errors.Is(err, ledger.ErrRule):
		fail(w, http.StatusUnprocessableEntity, "rule_invalid")
	case errors.Is(err, ledger.ErrNoRule):
		fail(w, http.StatusNotFound, "rule_not_found")
	case errors.Is(err, ledger.ErrRulesFull):
		fail(w, http.StatusConflict, "rules_full")
	case errors.Is(err, ledger.ErrLabels):
		fail(w, http.StatusUnprocessableEntity, "labels_invalid")
	case errors.Is(err, ledger.ErrFilter):
		fail(w, http.StatusUnprocessableEntity, "search_invalid")
	case errors.Is(err, ledger.ErrDiffers):
		fail(w, http.StatusConflict, "movements_differ")
	case errors.Is(err, ledger.ErrNoRate):
		fail(w, http.StatusNotFound, "rate_not_found")
	case errors.Is(err, ledger.ErrRateExists):
		fail(w, http.StatusConflict, "rate_exists")
	case errors.Is(err, ledger.ErrRate), errors.Is(err, money.ErrRate):
		fail(w, http.StatusUnprocessableEntity, "rate_invalid")
	case errors.Is(err, ledger.ErrTooLarge):
		fail(w, http.StatusUnprocessableEntity, "conversion_too_large")
	case errors.Is(err, ledger.ErrRefund):
		fail(w, http.StatusConflict, "refund_too_high")
	case errors.Is(err, ledger.ErrOpening):
		fail(w, http.StatusConflict, "opening_exists")
	case errors.Is(err, ledger.ErrDate):
		fail(w, http.StatusUnprocessableEntity, "date_invalid")
	case errors.Is(err, money.ErrCurrency), errors.Is(err, money.ErrFormat), errors.Is(err, money.ErrPrecision),
		errors.Is(err, money.ErrOverflow), errors.Is(err, ledger.ErrPostings):
		fail(w, http.StatusUnprocessableEntity, "amount_invalid")
	case errors.Is(err, ledger.ErrClosed):
		fail(w, http.StatusConflict, "account_closed")
	case errors.Is(err, ledger.ErrNotEmpty):
		fail(w, http.StatusConflict, "account_not_empty")
	case errors.Is(err, ledger.ErrNoProposal):
		fail(w, http.StatusNotFound, "proposal_not_found")
	case errors.Is(err, ledger.ErrDecided):
		fail(w, http.StatusConflict, "proposal_decided")
	case errors.Is(err, ledger.ErrProposal):
		fail(w, http.StatusUnprocessableEntity, "proposal_invalid")
	case errors.Is(err, ledger.ErrOperation):
		fail(w, http.StatusConflict, "operation_invalid")
	case errors.Is(err, space.ErrConflict), errors.Is(err, ledger.ErrConflict), errors.Is(err, ledger.ErrReversed):
		fail(w, http.StatusConflict, "changed_meanwhile")
	case errors.Is(err, sqlite.ErrNewerSchema):
		fail(w, http.StatusConflict, "newer_data")
	default:
		log.Printf("internal error: %v", err) // contains no request data
		fail(w, http.StatusInternalServerError, "internal")
	}
}

func fail(w http.ResponseWriter, status int, code string) {
	failWith(w, status, code, map[string]any{})
}

// failWith adds details to the code.
func failWith(w http.ResponseWriter, status int, code string, details map[string]any) {
	details["code"] = code
	reply(w, status, map[string]any{"error": details})
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
