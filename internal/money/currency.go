package money

import (
	"slices"
	"strings"
)

// ISO 4217 currencies in use, without funds, metals and test codes, grouped
// by the number of decimals. Amounts are stored with their scale, so a later
// change to this list cannot silently reinterpret them.
var byScale = map[int]string{
	0: `BIF CLP DJF GNF ISK JPY KMF KRW PYG RWF UGX VND VUV XAF XOF XPF`,
	2: `AED AFN ALL AMD AOA ARS AUD AWG AZN BAM BBD BDT BMD BND BOB BRL BSD BTN
		BWP BYN BZD CAD CDF CHF CNY COP CRC CUP CVE CZK DKK DOP DZD EGP ERN ETB
		EUR FJD FKP GBP GEL GHS GIP GMD GTQ GYD HKD HNL HTG HUF IDR ILS INR IRR
		JMD KES KGS KHR KPW KYD KZT LAK LBP LKR LRD LSL MAD MDL MGA MKD MMK MNT
		MOP MRU MUR MVR MWK MXN MYR MZN NAD NGN NIO NOK NPR NZD PAB PEN PGK PHP
		PKR PLN QAR RON RSD RUB SAR SBD SCR SDG SEK SGD SHP SLE SOS SRD SSP STN
		SVC SYP SZL THB TJS TMT TOP TRY TTD TWD TZS UAH USD UYU UZS VES WST XCD
		XCG YER ZAR ZMW ZWG`,
	3: `BHD IQD JOD KWD LYD OMR TND`,
}

var scales = func() map[string]int {
	m := map[string]int{}
	for scale, codes := range byScale {
		for code := range strings.FieldsSeq(codes) {
			m[code] = scale
		}
	}
	return m
}()

// Currencies returns the supported codes in alphabetical order.
func Currencies() []string {
	codes := make([]string, 0, len(scales))
	for code := range scales {
		codes = append(codes, code)
	}
	slices.Sort(codes)
	return codes
}

// Supported reports whether the code is known. Codes are upper case.
func Supported(code string) bool {
	_, ok := scales[code]
	return ok
}
