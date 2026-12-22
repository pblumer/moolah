// Package settings validates the choices made during setup.
package settings

import (
	"errors"
	"slices"
	"time"
	_ "time/tzdata" // Windows has no time zone database that Go can read

	"github.com/pblumer/moolah/internal/money"
)

// ErrInvalid means that a value is missing or not supported.
var ErrInvalid = errors.New("a setting is missing or not supported")

// Locales of the interface, matching web/locales.
var Locales = []string{"en", "de"}

// Settings are the language and time zone of a person, and the defaults of the
// instance for new financial spaces.
type Settings struct {
	Locale               string `json:"locale"`
	TimeZone             string `json:"time_zone"`
	Currency             string `json:"currency"`
	FiscalYearStartMonth int    `json:"fiscal_year_start_month"`
}

// Personal is the part every person chooses for themselves.
type Personal struct {
	Locale   string `json:"locale"`
	TimeZone string `json:"time_zone"`
}

// Defaults is the part of the instance, which the administrator chooses.
type Defaults struct {
	Currency             string `json:"currency"`
	FiscalYearStartMonth int    `json:"fiscal_year_start_month"`
}

// Validate checks every field.
func (s Settings) Validate() error {
	return errors.Join(Personal{s.Locale, s.TimeZone}.Validate(), Defaults{s.Currency, s.FiscalYearStartMonth}.Validate())
}

// Validate checks every field.
func (p Personal) Validate() error {
	// LoadLocation also accepts "" and "Local", which depend on the computer.
	if p.TimeZone == "" || p.TimeZone == "Local" {
		return ErrInvalid
	}
	if _, err := time.LoadLocation(p.TimeZone); err != nil || !slices.Contains(Locales, p.Locale) {
		return ErrInvalid
	}
	return nil
}

// Validate checks every field.
func (d Defaults) Validate() error {
	if !money.Supported(d.Currency) || d.FiscalYearStartMonth < 1 || d.FiscalYearStartMonth > 12 {
		return ErrInvalid
	}
	return nil
}
