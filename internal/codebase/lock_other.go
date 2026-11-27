//go:build !unix

package codebase

import "github.com/Dawil/draiver/internal/store"

// withLock is unlocked off unix; the write itself is still atomic (temp + rename).
func withLock(_ store.Root, fn func() error) error { return fn() }
