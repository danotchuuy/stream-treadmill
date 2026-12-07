//go:build !windows

package autostart

import "errors"

func Get() Status { return Status{} }

func Set(bool) error { return errors.New("starting with the system is only available on Windows") }
