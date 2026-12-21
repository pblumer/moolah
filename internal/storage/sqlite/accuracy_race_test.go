//go:build race

package sqlite

// The race detector makes the households slow, so fewer of them live.
const accuracySeeds = 2
