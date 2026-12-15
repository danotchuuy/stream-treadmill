package server

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/danotchuuy/stream-treadmill/internal/config"
)

// Sound files the user added for their actions live in a folder next to the
// settings file and are played by the overlay and the app.
const (
	maxSoundBytes = 5 << 20
	maxSounds     = 50
	// soundFilePrefix marks an action's sound as one of those files rather
	// than a built-in sound.
	soundFilePrefix = "file:"
)

var soundTypes = map[string]string{
	".mp3": "audio/mpeg",
	".wav": "audio/wav",
	".ogg": "audio/ogg",
}

func (s *Server) soundDir() string { return filepath.Join(s.App.Store.Dir(), "sounds") }

// soundName turns an uploaded file's name into a safe one, or reports why it
// cannot be used.
func soundName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	ext := strings.ToLower(filepath.Ext(name))
	if _, ok := soundTypes[ext]; !ok {
		return "", errors.New("sound files must be .mp3, .wav or .ogg")
	}
	stem := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == ' ', r == '.':
			return r
		}
		return '_'
	}, strings.TrimSuffix(name, filepath.Ext(name)))
	stem = strings.Trim(stem, " .")
	if stem == "" {
		stem = "sound"
	}
	if len(stem) > 60 {
		stem = strings.TrimRight(stem[:60], " .")
	}
	return stem + ext, nil
}

// validSound reports whether an action's sound setting is well formed: empty
// (use the overlay's alert sound), a built-in sound, or a sound file.
func validSound(v string) bool {
	if v == "" {
		return true
	}
	if name, ok := strings.CutPrefix(v, soundFilePrefix); ok {
		clean, err := soundName(name)
		return err == nil && clean == name
	}
	for _, b := range config.AlertSounds {
		if v == b {
			return true
		}
	}
	return false
}

// sounds lists the sound files, by name.
func (s *Server) sounds() []string {
	entries, _ := os.ReadDir(s.soundDir())
	names := []string{}
	for _, e := range entries {
		if _, ok := soundTypes[strings.ToLower(filepath.Ext(e.Name()))]; ok && e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	return names
}

func (s *Server) soundRoutes(handle func(string, handler)) {
	handle("POST /api/sounds", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name string `json:"name"`
			Data string `json:"data"` // base64
		}
		// Base64 is a third larger than the file it carries.
		if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxSoundBytes*3/2)).Decode(&in); err != nil {
			return fmt.Errorf("that file is too large; sound files can be up to %d MB", maxSoundBytes>>20)
		}
		name, err := soundName(in.Name)
		if err != nil {
			return err
		}
		data, err := base64.StdEncoding.DecodeString(in.Data)
		if err != nil || len(data) == 0 {
			return errors.New("that file could not be read")
		}
		if len(data) > maxSoundBytes {
			return fmt.Errorf("that file is too large; sound files can be up to %d MB", maxSoundBytes>>20)
		}
		existing := s.sounds()
		replacing := false
		for _, n := range existing {
			replacing = replacing || strings.EqualFold(n, name)
		}
		if !replacing && len(existing) >= maxSounds {
			return fmt.Errorf("at most %d sound files; remove one first", maxSounds)
		}
		if err := os.MkdirAll(s.soundDir(), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(s.soundDir(), name), data, 0o644); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, map[string]any{"name": name, "config": s.publicConfig()})
		return nil
	})
	handle("POST /api/sounds/remove", func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Name string `json:"name"`
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		name, err := soundName(in.Name)
		if err != nil || name != in.Name {
			return errors.New("no such sound file")
		}
		if err := os.Remove(filepath.Join(s.soundDir(), name)); err != nil {
			return errors.New("no such sound file")
		}
		writeJSON(w, http.StatusOK, s.publicConfig())
		return nil
	})
	handle("GET /api/sounds/{name}", func(w http.ResponseWriter, r *http.Request) error {
		name, err := soundName(r.PathValue("name"))
		if err != nil || name != r.PathValue("name") {
			http.NotFound(w, r)
			return nil
		}
		path := filepath.Join(s.soundDir(), name)
		if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
			http.NotFound(w, r)
			return nil
		}
		w.Header().Set("Content-Type", soundTypes[strings.ToLower(filepath.Ext(name))])
		// A replaced file keeps its name, so the page must ask again.
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, path)
		return nil
	})
}
