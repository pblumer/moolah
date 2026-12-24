//go:build race

package instance

// The race detector makes these tests about ten times slower, and most of them
// use one goroutine at a time. So they take fewer rounds under it; the launch
// jobs run them in full without it.
const raceDetector = true
