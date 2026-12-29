package manifest

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"

	"go.yaml.in/yaml/v3"
)

// MaxYAMLSize is the largest manifest accepted, in bytes.
const MaxYAMLSize = 64 << 10

// ParseYAML decodes and validates a manifest in YAML form. It accepts plain
// YAML only: anchors, aliases, tags, several documents and duplicate keys are
// errors, as well as everything that ParseJSON rejects.
func ParseYAML(data []byte) (*Manifest, error) {
	converted, err := yamlToJSON(data)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	return ParseJSON(converted)
}

func yamlToJSON(data []byte) ([]byte, error) {
	if len(data) > MaxYAMLSize {
		return nil, fmt.Errorf("must not be larger than %d KB", MaxYAMLSize>>10)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the file is empty")
		}
		return nil, err
	}
	if err := dec.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("must have a single YAML document")
	}

	var out bytes.Buffer
	enc := jsontext.NewEncoder(&out)
	if err := writeNode(enc, doc.Content[0]); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeNode(enc *jsontext.Encoder, n *yaml.Node) error {
	fail := func(format string, args ...any) error {
		return fmt.Errorf("line %d: %s", n.Line, fmt.Sprintf(format, args...))
	}
	switch {
	case n.Kind == yaml.AliasNode:
		return fail("aliases are not allowed")
	case n.Anchor != "":
		return fail("anchors are not allowed")
	case n.Style&yaml.TaggedStyle != 0:
		return fail("tags are not allowed")
	}

	switch n.Kind {
	case yaml.MappingNode:
		if err := enc.WriteToken(jsontext.BeginObject); err != nil {
			return err
		}
		seen := make(map[string]bool)
		for i := 0; i < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || key.Anchor != "" || key.Style&yaml.TaggedStyle != 0 {
				return fmt.Errorf("line %d: keys must be plain text", key.Line)
			}
			if seen[key.Value] {
				return fmt.Errorf("line %d: duplicate key %q", key.Line, key.Value)
			}
			seen[key.Value] = true
			if err := enc.WriteToken(jsontext.String(key.Value)); err != nil {
				return fmt.Errorf("line %d: %w", key.Line, err)
			}
			if err := writeNode(enc, value); err != nil {
				return err
			}
		}
		return enc.WriteToken(jsontext.EndObject)

	case yaml.SequenceNode:
		if err := enc.WriteToken(jsontext.BeginArray); err != nil {
			return err
		}
		for _, item := range n.Content {
			if err := writeNode(enc, item); err != nil {
				return err
			}
		}
		return enc.WriteToken(jsontext.EndArray)
	}

	switch n.Tag {
	case "!!str", "!!timestamp":
		if err := enc.WriteToken(jsontext.String(n.Value)); err != nil {
			return fail("%v", err)
		}
		return nil
	case "!!int":
		var number int64
		if err := n.Decode(&number); err != nil {
			return fail("%q is not a valid number", n.Value)
		}
		return enc.WriteToken(jsontext.Int(number))
	case "!!bool":
		return fail("%s is not expected here, quote it if it is text", n.Value)
	case "!!null":
		return fail("the value is missing")
	default:
		return fail("%q is not supported here, quote it if it is text", n.Value)
	}
}
