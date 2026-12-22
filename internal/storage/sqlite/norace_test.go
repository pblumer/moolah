//go:build !race

package sqlite

const raceDetector = false

// accuracySeeds is how many times each family lives through its year.
const accuracySeeds = 8
