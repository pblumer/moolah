// Package settings validates the choices made during setup.
package settings

import (
	"errors"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // Windows has no time zone database that Go can read
)

// ErrInvalid means that a value is missing or not supported.
var ErrInvalid = errors.New("a setting is missing or not supported")

// Locales of the interface, matching web/locales.
var Locales = []string{"en", "de"}

// currencies in use according to ISO 4217, without funds, metals and test codes.
var currencies = strings.Fields(`
AED AFN ALL AMD AOA ARS AUD AWG AZN BAM BBD BDT BHD BIF BMD BND BOB BRL BSD BTN
BWP BYN BZD CAD CDF CHF CLP CNY COP CRC CUP CVE CZK DJF DKK DOP DZD EGP ERN ETB
EUR FJD FKP GBP GEL GHS GIP GMD GNF GTQ GYD HKD HNL HTG HUF IDR ILS INR IQD IRR
ISK JMD JOD JPY KES KGS KHR KMF KPW KRW KWD KYD KZT LAK LBP LKR LRD LSL LYD MAD
MDL MGA MKD MMK MNT MOP MRU MUR MVR MWK MXN MYR MZN NAD NGN NIO NOK NPR NZD OMR
PAB PEN PGK PHP PKR PLN PYG QAR RON RSD RUB RWF SAR SBD SCR SDG SEK SGD SHP SLE
SOS SRD SSP STN SVC SYP SZL THB TJS TMT TND TOP TRY TTD TWD TZS UAH UGX USD UYU
UZS VES VND VUV WST XAF XCD XCG XOF XPF YER ZAR ZMW ZWG`)

// Currencies returns the supported codes in alphabetical order.
func Currencies() []string { return slices.Clone(currencies) }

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
	if !slices.Contains(Locales, s.Locale) || !slices.Contains(currencies, s.Currency) ||
		s.FiscalYearStartMonth < 1 || s.FiscalYearStartMonth > 12 {
		return ErrInvalid
	}
	return nil
}
