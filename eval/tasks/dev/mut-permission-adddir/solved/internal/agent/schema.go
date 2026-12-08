package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

// checkInput validates input against the tool's JSON schema: it must be an
// object, carry every required property, and each property that has a basic
// "type" must match it. Nothing else of JSON Schema is looked at. An empty or
// unreadable schema accepts anything.
func checkInput(schema, input json.RawMessage) error {
	var s struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if len(schema) == 0 || json.Unmarshal(schema, &s) != nil {
		return nil
	}
	var in map[string]json.RawMessage
	if err := json.Unmarshal(input, &in); err != nil {
		return errors.New("arguments must be a JSON object")
	}
	for _, name := range s.Required {
		if _, ok := in[name]; !ok {
			return fmt.Errorf("missing required argument %q", name)
		}
	}
	for name, raw := range in {
		if want := s.Properties[name].Type; want != "" && !hasType(raw, want) {
			return fmt.Errorf("argument %q must be of type %s", name, want)
		}
	}
	return nil
}

func hasType(raw json.RawMessage, want string) bool {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return false
	}
	switch want {
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "integer":
		f, ok := v.(float64)
		return ok && f == math.Trunc(f)
	case "array":
		_, ok := v.([]any)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	}
	return want == "null" && v == nil
}
