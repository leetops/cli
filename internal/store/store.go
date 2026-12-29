// Package store keeps the open scenario and the progress of the player in a
// folder of their computer.
package store

import (
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/leetops/cli/scenario"
)

// Store is the folder with the local state.
type Store struct{ Dir string }

// Open returns the store in $LEETOPS_HOME, or in ~/.leetops.
func Open() (*Store, error) {
	if dir := os.Getenv("LEETOPS_HOME"); dir != "" {
		dir, err := filepath.Abs(dir)
		return &Store{dir}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &Store{filepath.Join(home, ".leetops")}, nil
}

// Session is the open scenario.
type Session struct {
	Scenario  scenario.Published `json:"scenario"`
	Container string             `json:"container"`
	Cluster   string             `json:"cluster,omitempty"`
	StartedAt time.Time          `json:"started_at"`
	Hints     int                `json:"hints"`

	// FixedAt is when every check passed for the first time.
	FixedAt time.Time `json:"fixed_at,omitzero"`
	Solved  bool      `json:"solved"`
}

// Name identifies the scenario to the player. A local folder has no number.
func (s *Session) Name() string {
	if s.Scenario.ID == "" {
		return s.Scenario.Slug
	}
	return s.Scenario.ID
}

// Record is the first time that a scenario was solved.
type Record struct {
	SolvedAt time.Time `json:"solved_at"`
	Seconds  int       `json:"seconds"`
	Hints    int       `json:"hints"`
}

// Session returns the open scenario, or nil if there is none.
func (s *Store) Session() (*Session, error) {
	var session Session
	if ok, err := s.read("session.json", &session); !ok {
		return nil, err
	}
	return &session, nil
}

// SaveSession replaces the open scenario.
func (s *Store) SaveSession(session *Session) error { return s.write("session.json", session) }

// ClearSession forgets the open scenario.
func (s *Store) ClearSession() error {
	err := os.Remove(filepath.Join(s.Dir, "session.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Progress returns the solved scenarios by number.
func (s *Store) Progress() (map[string]Record, error) {
	progress := make(map[string]Record)
	_, err := s.read("progress.json", &progress)
	return progress, err
}

// AddRecord stores a solved scenario, unless it was solved before.
func (s *Store) AddRecord(id string, record Record) error {
	progress, err := s.Progress()
	if err != nil {
		return err
	}
	if _, ok := progress[id]; ok {
		return nil
	}
	progress[id] = record
	return s.write("progress.json", progress)
}

// UpdateCheck is the last time that the CLI looked for a new version.
type UpdateCheck struct {
	CheckedAt time.Time `json:"checked_at"`
	Latest    string    `json:"latest"`
}

// UpdateCheck returns the last check, or an empty one.
func (s *Store) UpdateCheck() (UpdateCheck, error) {
	var check UpdateCheck
	_, err := s.read("update.json", &check)
	return check, err
}

// SaveUpdateCheck replaces the last check.
func (s *Store) SaveUpdateCheck(check UpdateCheck) error { return s.write("update.json", check) }

func (s *Store) read(name string, v any) (bool, error) {
	data, err := os.ReadFile(filepath.Join(s.Dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) write(name string, v any) error {
	data, err := scenario.Encode(v)
	if err != nil {
		return err
	}
	return WriteFile(filepath.Join(s.Dir, name), data)
}

// WriteFile replaces a file in one step, so that it is never half written.
func WriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
