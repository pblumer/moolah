//go:build race

package sqlite

// The race detector makes the tests several times slower. It looks for
// unsafe sharing between goroutines, which a few rounds find as well as many,
// so long tests take fewer rounds under it; the launch jobs run them in full
// without it.
const raceDetector = true

// accuracySeeds is how many times each family lives through its year.
const accuracySeeds = 1
