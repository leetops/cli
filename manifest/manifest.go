// Package manifest defines the scenario manifest and validates it.
package manifest

import (
	"bytes"
	_ "embed"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
)

// SchemaVersion is the newest manifest format supported by this package. Version
// 2 adds the environment.
const SchemaVersion = 2

// Kubernetes is the environment with a cluster next to the container of the
// player.
const Kubernetes = "kubernetes"

// ErrNewerSchema means that the manifest needs a newer version of the CLI.
var ErrNewerSchema = errors.New("the manifest uses a newer schema_version than this program supports")

//go:embed scenario.schema.json
var schema []byte

// Schema returns the JSON schema of the manifest.
func Schema() []byte {
	return bytes.Clone(schema)
}

// Manifest describes a scenario as its author writes it. The number and the
// image are not part of it: they are assigned when the scenario is published.
type Manifest struct {
	SchemaVersion    int        `json:"schema_version"`
	Title            string     `json:"title"`
	Category         string     `json:"category"`
	Difficulty       Difficulty `json:"difficulty"`
	EstimatedMinutes int        `json:"estimated_minutes"`
	Author           string     `json:"author,omitempty"`
	Environment      string     `json:"environment,omitempty"`
	Ports            []int      `json:"ports,omitempty"`
	Checks           []Check    `json:"checks"`
	Hints            []string   `json:"hints"`
	RootCause        RootCause  `json:"root_cause"`
}

// RootCause is the question asked once every check passes. Options maps an
// identifier to its text, and Answer is the identifier of the right option.
type RootCause struct {
	Options map[string]string `json:"options"`
	Answer  string            `json:"answer"`
}

// Difficulty is the difficulty level of a scenario.
type Difficulty string

// Supported difficulty levels.
const (
	Easy   Difficulty = "easy"
	Medium Difficulty = "medium"
	Hard   Difficulty = "hard"
)

// Check is one condition of a solved scenario. Exactly one of HTTP, TCP and
// Exec is set.
type Check struct {
	Name string     `json:"name"`
	HTTP *HTTPCheck `json:"http,omitempty"`
	TCP  *TCPCheck  `json:"tcp,omitempty"`
	Exec *ExecCheck `json:"exec,omitempty"`
}

// HTTPCheck passes when a GET request returns Status and the body contains
// Contains.
type HTTPCheck struct {
	Port     int    `json:"port"`
	Path     string `json:"path"`
	Status   int    `json:"status"`
	Contains string `json:"contains,omitempty"`
}

// TCPCheck passes when Port accepts a connection.
type TCPCheck struct {
	Port int `json:"port"`
}

// ExecCheck passes when Command exits with status 0 inside the container.
type ExecCheck struct {
	Command []string `json:"command"`
}

// ParseJSON decodes and validates a manifest in JSON form. Unknown fields,
// duplicate fields and null values are errors.
func ParseJSON(data []byte) (*Manifest, error) {
	var m Manifest
	if err := DecodeStrict(data, &m); err != nil {
		return nil, fmt.Errorf("decode manifest: %w", err)
	}
	if m.SchemaVersion > SchemaVersion {
		return nil, ErrNewerSchema
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("invalid manifest: %w", err)
	}
	return &m, nil
}

// DecodeStrict decodes JSON into v. Unknown fields, duplicate fields and null
// values are errors.
func DecodeStrict(data []byte, v any) error {
	if err := rejectNull(data); err != nil {
		return err
	}
	return json.Unmarshal(data, v, json.RejectUnknownMembers(true))
}

// rejectNull reports null values, which would otherwise decode as if the field
// were absent.
func rejectNull(data []byte) error {
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.ReadToken()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if tok.Kind() == 'n' {
			return fmt.Errorf("null is not allowed at %q", dec.StackPointer())
		}
	}
}
