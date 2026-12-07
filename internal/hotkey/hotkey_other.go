//go:build !windows

package hotkey

// Manager does nothing outside Windows.
type Manager struct {
	Handle func(cmd string)
}

func (m *Manager) Apply(map[string]string) Status { return m.Status() }

func (m *Manager) Status() Status {
	return Status{Commands: Commands, Errors: map[string]string{}}
}
