package browseragent

import (
	"encoding/json"
	"errors"
	"github.com/google/jsonschema-go/jsonschema"
	"github.com/vietbui/chat-quality-agent/ai"
)

func ValidateToolArguments(tools []ai.ToolSpec, name string, args json.RawMessage) error {
	var params map[string]any
	if json.Unmarshal(args, &params) != nil || params == nil {
		return errors.New("browser arguments must be an object")
	}
	for _, tool := range tools {
		if tool.Name != name {
			continue
		}
		if tool.Parameters == nil {
			return nil
		}
		raw, err := json.Marshal(tool.Parameters)
		if err != nil {
			return err
		}
		var schema jsonschema.Schema
		if err = json.Unmarshal(raw, &schema); err != nil {
			return err
		}
		resolved, err := schema.Resolve(nil)
		if err != nil {
			return err
		}
		if resolved.Validate(params) != nil {
			return errors.New("arguments do not match browser tool schema")
		}
		return nil
	}
	return errors.New("browser tool not available")
}
