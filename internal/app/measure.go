//go:build measure

package app

import "github.com/pblumer/moolah/internal/storage/sqlite"

// StoreForMeasure gives "make measure" the store to fill; it exists only in
// builds with the tag measure. It is nil until the instance is open.
func (a *App) StoreForMeasure() *sqlite.Store {
	if o := a.open.Load(); o != nil {
		return o.instance.Store()
	}
	return nil
}
