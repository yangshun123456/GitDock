//go:build windows

package env

// HydrateLoginShellEnv is a no-op on Windows because GUI apps inherit standard user PATH and credential helpers.
func HydrateLoginShellEnv() {}
