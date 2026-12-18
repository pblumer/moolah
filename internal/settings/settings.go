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

// Validate checks every field.
func (s Settings) Validate() error {
	// LoadLocation also accepts "" and "Local", which depend on the computer.
	if s.TimeZone == "" || s.TimeZone == "Local" {
		return ErrInvalid
	}
	if _, err := time.LoadLocation(s.TimeZone); err != nil {
		return ErrInvalid
	}
	if !slices.Contains(Locales, s.Locale) || !money.Supported(s.Currency) ||
		s.FiscalYearStartMonth < 1 || s.FiscalYearStartMonth > 12 {
		return ErrInvalid
	}
	return nil
}
