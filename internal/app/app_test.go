package app_test

import (
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"github.com/pblumer/moolah/internal/app"
	"github.com/pblumer/moolah/internal/identity"
	"github.com/pblumer/moolah/internal/importer"
	"github.com/pblumer/moolah/internal/instance"
	"github.com/pblumer/moolah/internal/ledger"
	"github.com/pblumer/moolah/internal/money"
	"github.com/pblumer/moolah/internal/settings"
	"github.com/pblumer/moolah/internal/space"
	"github.com/pblumer/moolah/internal/vault"
)

// TestExpiredFiles runs the program with an invented clock: a kept statement
// file goes on its day, also when the program was closed or runs through.
func TestExpiredFiles(t *testing.T) {
	if raceDetector {
		t.Skip("the backups look at the clock every invented minute, which takes long under the race detector")
	}
	const passphrase = "synthetic passphrase"
	path := filepath.Join(t.TempDir(), "data")
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		start := func() *app.App {
			t.Helper()
			dir, err := instance.Acquire(path)
			if err != nil {
				t.Fatal(err)
			}
			return app.New(dir)
		}
		stop := func(a *app.App) {
			t.Helper()
			if err := a.Close(); err != nil {
				t.Fatal(err)
			}
		}
		dir, err := instance.Acquire(path)
		if err != nil {
			t.Fatal(err)
		}
		v, _, err := vault.New(passphrase)
		if err != nil {
			t.Fatal(err)
		}
		if err := dir.Setup(ctx, v, nil); err != nil {
			t.Fatal(err)
		}
		a := app.New(dir)
		token, err := a.Unlock(ctx, passphrase)
		if err != nil {
			t.Fatal(err)
		}
		_, anna, err := a.CreateOwner(ctx, token, identity.Owner{LoginName: "anna", Password: "synthetic password",
			Settings: settings.Settings{Locale: "en", TimeZone: "UTC", Currency: "CHF", FiscalYearStartMonth: 1}})
		if err != nil {
			t.Fatal(err)
		}
		home, err := a.Spaces().Create(ctx, anna.ID, space.Private, space.Details{Name: "Home", Currency: "CHF", FiscalYearStartMonth: 1,
			KeepOriginals: true, KeepMonths: 3})
		if err != nil {
			t.Fatal(err)
		}
		scope, err := a.Spaces().Authorize(ctx, anna.ID, home.ID, space.Manage)
		if err != nil {
			t.Fatal(err)
		}
		nothing, err := money.New(0, "CHF")
		if err != nil {
			t.Fatal(err)
		}
		// Two files, the second a day later.
		var ids []string
		for _, day := range []string{"2000-01-01", "2000-01-02"} {
			account, err := a.Ledger().CreateAccount(ctx, scope, uuid.New().String(), ledger.NewAccount{Kind: ledger.Cash, Currency: "CHF",
				Details: ledger.Details{Name: "Purse"}, Opening: nothing, OpeningDate: "2000-01-01"})
			if err != nil {
				t.Fatal(err)
			}
			draft, err := a.Ledger().PrepareImport(ctx, scope, uuid.New().String(), ledger.ImportInput{AccountID: account.ID,
				File: []byte("Date;Text;Amount\n" + day + ";Shop;-5.50\n"), Mapping: &importer.Profile{Separator: ";", Currency: "CHF",
					Dates: importer.YearFirst, Decimal: ".", Booked: importer.Column{Title: "Date"}, Amount: importer.Column{Title: "Amount"},
					Texts: []importer.Column{{Title: "Text"}}}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.Ledger().BookImport(ctx, scope, uuid.New().String(), draft.ID, draft.Token, "en"); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, draft.ID)
			stop(a)
			time.Sleep(24 * time.Hour)
			a = start()
			if _, err := a.Unlock(ctx, passphrase); err != nil {
				t.Fatal(err)
			}
		}
		expect := func(when string, kept ...bool) {
			t.Helper()
			synctest.Wait()
			for i, id := range ids {
				im, err := a.Ledger().Import(ctx, scope, id)
				if err != nil || (im.OriginalSize > 0) != kept[i] {
					t.Errorf("%s, %s: file %d has %d bytes until %s, %v", when, time.Now().UTC().Format(time.DateTime), i+1, im.OriginalSize, im.OriginalUntil, err)
				}
			}
		}
		expect("soon", true, true)

		// Closed over the day of the first one, 2000-04-01
		stop(a)
		time.Sleep(time.Until(time.Date(2000, 4, 1, 23, 40, 0, 0, time.UTC)))
		a = start()
		defer stop(a)
		if _, err := a.Unlock(ctx, passphrase); err != nil {
			t.Fatal(err)
		}
		expect("after opening", false, true)

		// Open when the day of the second one begins
		time.Sleep(time.Until(time.Date(2000, 4, 1, 23, 59, 59, 0, time.UTC)))
		expect("the evening before", false, true)
		time.Sleep(16 * time.Minute)
		expect("on the day", false, false)
	})
}
