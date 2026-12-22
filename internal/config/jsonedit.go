package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// member is one key of a JSON object with its value as written.
type member struct {
	name  string
	value json.RawMessage
}

// removeKey removes the member at path from object, and any parent the removal
// leaves empty. Names match whatever their case, as encoding/json matches them.
func removeKey(object json.RawMessage, path []string) (json.RawMessage, bool, error) {
	members, err := decodeMembers(object)
	if err != nil {
		return nil, false, err
	}
	var kept []member
	removed := false
	for _, m := range members {
		if !strings.EqualFold(m.name, path[0]) {
			kept = append(kept, m)
			continue
		}
		if len(path) == 1 {
			removed = true
			continue
		}
		child, childRemoved, err := removeKey(m.value, path[1:])
		if err != nil {
			return nil, false, fmt.Errorf("%s: %w", m.name, err)
		}
		if childRemoved {
			removed = true
			if string(child) == "{}" {
				continue
			}
			m.value = child
		}
		kept = append(kept, m)
	}
	if !removed {
		return object, false, nil
	}
	edited, err := encodeMembers(kept)
	return edited, true, err
}

// decodeMembers returns object's members in order; null has none.
func decodeMembers(object json.RawMessage) ([]member, error) {
	dec := json.NewDecoder(bytes.NewReader(object))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if tok == nil {
		return nil, nil
	}
	if tok != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var members []member
	for dec.More() {
		var m member
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		m.name, _ = tok.(string)
		if err := dec.Decode(&m.value); err != nil {
			return nil, err
		}
		members = append(members, m)
	}
	return members, nil
}

// encodeMembers writes members as a JSON object, in order.
func encodeMembers(members []member) (json.RawMessage, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, m := range members {
		if i > 0 {
			buf.WriteByte(',')
		}
		name, err := marshalIndent(m.name)
		if err != nil {
			return nil, err
		}
		buf.Write(name)
		buf.WriteByte(':')
		buf.Write(m.value)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}
