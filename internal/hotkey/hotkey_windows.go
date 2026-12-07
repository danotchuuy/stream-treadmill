package hotkey

import (
	"maps"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	procRegisterHotKey   = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey = user32.NewProc("UnregisterHotKey")
	procGetMessage       = user32.NewProc("GetMessageW")
	procPeekMessage      = user32.NewProc("PeekMessageW")
	procPostThreadMsg    = user32.NewProc("PostThreadMessageW")
)

const (
	wmHotkey     = 0x0312
	wmApply      = 0x8000 + 1 // WM_APP + 1: rebind from Manager.want
	modNoRepeat  = 0x4000
	firstHotkey  = 1
	applyTimeout = 3 * time.Second
)

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

// Manager owns the registered hotkeys. Windows ties them to the thread that
// registered them, so one locked thread registers, listens and unregisters.
type Manager struct {
	// Handle is called, on its own goroutine, with the command of each
	// hotkey pressed.
	Handle func(cmd string)

	start sync.Once
	tid   uint32
	ready chan struct{}

	mu      sync.Mutex
	want    map[string]string
	applied chan struct{}
	errs    map[string]string
}

func (m *Manager) loop() {
	runtime.LockOSThread()
	m.tid = windows.GetCurrentThreadId()
	var q msg
	// Touching the queue creates it, so messages can be posted to the thread.
	procPeekMessage.Call(uintptr(unsafe.Pointer(&q)), 0, 0, 0, 0)
	close(m.ready)

	bound := map[int]string{} // hotkey id to command
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&q)), 0, 0, 0)
		if int32(r) <= 0 {
			return
		}
		switch q.message {
		case wmHotkey:
			if cmd, ok := bound[int(q.wParam)]; ok && m.Handle != nil {
				go m.Handle(cmd)
			}
		case wmApply:
			for id := range bound {
				procUnregisterHotKey.Call(0, uintptr(id))
			}
			clear(bound)
			m.mu.Lock()
			errs := map[string]string{}
			for i, cmd := range Commands {
				combo := m.want[cmd]
				if combo == "" {
					continue
				}
				mods, vk, err := Parse(combo)
				if err != nil {
					errs[cmd] = err.Error()
					continue
				}
				id := firstHotkey + i
				if r, _, _ := procRegisterHotKey.Call(0, uintptr(id), uintptr(mods|modNoRepeat), uintptr(vk)); r == 0 {
					errs[cmd] = combo + " is already used by another program or command"
					continue
				}
				bound[id] = cmd
			}
			m.errs = errs
			if m.applied != nil {
				close(m.applied)
				m.applied = nil
			}
			m.mu.Unlock()
		}
	}
}

// Apply replaces the registered hotkeys with the given command-to-combination
// bindings and reports what could not be registered.
func (m *Manager) Apply(bindings map[string]string) Status {
	m.start.Do(func() {
		m.ready = make(chan struct{})
		go m.loop()
		<-m.ready
	})
	done := make(chan struct{})
	m.mu.Lock()
	m.want, m.applied = maps.Clone(bindings), done
	m.mu.Unlock()
	procPostThreadMsg.Call(uintptr(m.tid), wmApply, 0, 0)
	select {
	case <-done:
	case <-time.After(applyTimeout):
	}
	return m.Status()
}

// Status reports the outcome of the last Apply.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	errs := maps.Clone(m.errs)
	if errs == nil {
		errs = map[string]string{}
	}
	return Status{Supported: true, Commands: Commands, Errors: errs}
}
