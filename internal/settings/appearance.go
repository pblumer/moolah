package settings

import "slices"

// Themes of the interface, matching web/static/style.css.
var Themes = []string{"mountains", "ledger", "colors"}

// Schemes are light and dark; "device" follows the device.
var Schemes = []string{"device", "light", "dark"}

// Appearance is how the interface looks for a person.
type Appearance struct {
	Theme  string `json:"theme"`
	Scheme string `json:"scheme"`
}

// Validate checks both fields.
func (a Appearance) Validate() error {
	if !slices.Contains(Themes, a.Theme) || !slices.Contains(Schemes, a.Scheme) {
		return ErrInvalid
	}
	return nil
}
