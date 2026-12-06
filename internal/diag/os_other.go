//go:build !windows

package diag

func osVersion() string { return "non-Windows host" }
