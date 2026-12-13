//go:build !windows

package cacheproxy

// POSIX rename replaces the destination atomically for readers, so opening a
// published video pathname has no transient refusal. See the Windows variant.
func transientFileRefusal(error) bool { return false }
