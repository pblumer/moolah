package httpserver

import (
	"encoding/json"

	"github.com/pblumer/moolah/internal/branding"
)

const manifestName = "manifest.webmanifest"

// manifest describes the page for a device that puts it beside its programs.
// The colors are those of the theme "mountains"; see unreachable.css.
func manifest() []byte {
	type icon struct {
		Src     string `json:"src"`
		Sizes   string `json:"sizes"`
		Type    string `json:"type"`
		Purpose string `json:"purpose"`
	}
	data, err := json.Marshal(struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		ShortName  string `json:"short_name"`
		StartURL   string `json:"start_url"`
		Scope      string `json:"scope"`
		Display    string `json:"display"`
		Theme      string `json:"theme_color"`
		Background string `json:"background_color"`
		Icons      []icon `json:"icons"`
	}{"/", branding.Name, branding.Name, "/", "/", "standalone", "#0e4a5c", "#0e4a5c", []icon{
		{"/icons/192.png", "192x192", "image/png", "any"},
		{"/icons/512.png", "512x512", "image/png", "any"},
		// Systems cut this one into a shape of their own.
		{"/icons/full.png", "512x512", "image/png", "maskable"},
	}})
	if err != nil {
		panic(err) // unreachable: only constants
	}
	return data
}
