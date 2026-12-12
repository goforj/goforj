//go:build !darwin || !cgo

package devwatch

// darwinBackend leaves automatic selection on filtered polling without CoreServices.
func darwinBackend() devWatchBackend { return nil }
