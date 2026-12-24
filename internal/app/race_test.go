//go:build race

package app_test

// The race detector makes the test here about ten times slower. The launch
// jobs run it without.
const raceDetector = true
