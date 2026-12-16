package browseragent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

const (
	PostconditionURLContains = "url_contains"
	PostconditionElementText = "element_text"
	PostconditionFileExists  = "file_exists"
	PostconditionDataSchema  = "data_schema"

	maxPostconditionSchemaBytes = 32 << 10
	maxVerifierEvidenceBytes    = 32 << 10
	maxVerifierReasonBytes      = 500
)

type Verdict struct {
	Pass   bool   `json:"pass"`
	Reason string `json:"reason"`
	Source string `json:"source"`
}

type Verifier struct {
	Model        Model
	ArtifactRoot string
}

// ValidatePostcondition rejects plans that cannot be checked deterministically.
// It is exported so the planner can validate every generated step before saving it.
func ValidatePostcondition(postcondition Postcondition) error {
	switch postcondition.Kind {
	case PostconditionURLContains, PostconditionElementText:
		if blankOrLong(postcondition.Value, 500) || postcondition.Path != "" || len(postcondition.Schema) != 0 {
			return fmt.Errorf("%s requires a value", postcondition.Kind)
		}
	case PostconditionFileExists:
		if !validArtifactPath(postcondition.Path) || postcondition.Value != "" || len(postcondition.Schema) != 0 {
			return errors.New("file_exists requires a local artifact path")
		}
	case PostconditionDataSchema:
		if postcondition.Path != "" || postcondition.Value != "" {
			return errors.New("data_schema requires only schema")
		}
		if _, err := resolveSchema(postcondition.Schema); err != nil {
			return fmt.Errorf("invalid data_schema: %w", err)
		}
	default:
		return fmt.Errorf("unsupported postcondition %q", postcondition.Kind)
	}
	return nil
}

// Verify checks supported postconditions in code. AI is used only when a
// browser snapshot omitted the field required for a URL or text assertion.
func (v Verifier) Verify(ctx context.Context, postcondition Postcondition, snapshot Snapshot, data json.RawMessage) (Verdict, error) {
	if err := ValidatePostcondition(postcondition); err != nil {
		return Verdict{}, err
	}

	switch postcondition.Kind {
	case PostconditionURLContains:
		// Check static SPA routes locally. The model and persisted progress
		// still receive only the URL without its query and fragment.
		location := snapshot.URL
		if _, safe := configuredPage(snapshot.location); safe {
			location = snapshot.location
		}
		if location != "" {
			return codeVerdict(strings.Contains(location, postcondition.Value), "current URL contains expected text", "current URL does not contain expected text"), nil
		}
	case PostconditionElementText:
		if snapshot.Text != "" {
			return codeVerdict(strings.Contains(snapshot.Text, postcondition.Value), "snapshot contains expected element text", "snapshot does not contain expected element text"), nil
		}
	case PostconditionFileExists:
		return v.verifyFile(postcondition.Path)
	case PostconditionDataSchema:
		return verifyDataSchema(postcondition.Schema, data)
	}

	return v.verifyWithAI(ctx, postcondition, snapshot, data)
}

func codeVerdict(pass bool, success, failure string) Verdict {
	if pass {
		return Verdict{Pass: true, Reason: success, Source: "code"}
	}
	return Verdict{Pass: false, Reason: failure, Source: "code"}
}

func validArtifactPath(path string) bool {
	return len(path) <= 255 && !strings.ContainsAny(path, "\\:") && path != "" && path != "." && filepath.IsLocal(path) && filepath.Clean(path) == path && !strings.ContainsRune(path, 0)
}

func (v Verifier) verifyFile(path string) (Verdict, error) {
	if v.ArtifactRoot == "" {
		return Verdict{}, errors.New("artifact root is not configured")
	}
	root, err := os.OpenRoot(v.ArtifactRoot)
	if err != nil {
		return Verdict{}, fmt.Errorf("open artifact root: %w", err)
	}
	defer root.Close()

	info, err := root.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return codeVerdict(false, "", "artifact file does not exist"), nil
	}
	if err != nil {
		return Verdict{}, fmt.Errorf("open artifact: %w", err)
	}
	if !info.Mode().IsRegular() {
		return codeVerdict(false, "", "artifact path is not a regular file"), nil
	}
	return codeVerdict(true, "artifact file exists", ""), nil
}

func resolveSchema(raw json.RawMessage) (*jsonschema.Resolved, error) {
	if len(raw) == 0 || len(raw) > maxPostconditionSchemaBytes {
		return nil, errors.New("schema is empty or too large")
	}
	var schema jsonschema.Schema
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&schema); err != nil {
		return nil, err
	}
	if err := requireEOF(decoder); err != nil {
		return nil, err
	}
	// A nil loader deliberately rejects non-local references. Local #/$defs
	// references remain available for useful structured output contracts.
	return schema.Resolve(nil)
}

func verifyDataSchema(schemaRaw, data json.RawMessage) (Verdict, error) {
	resolved, err := resolveSchema(schemaRaw)
	if err != nil {
		return Verdict{}, fmt.Errorf("resolve data schema: %w", err)
	}
	if len(data) == 0 || len(data) > maxVerifierEvidenceBytes {
		return codeVerdict(false, "", "structured data is missing or too large"), nil
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&value); err != nil {
		return codeVerdict(false, "", "structured data is not valid JSON"), nil
	}
	if err := requireEOF(decoder); err != nil {
		return codeVerdict(false, "", "structured data contains trailing JSON"), nil
	}
	if err := resolved.Validate(value); err != nil {
		return codeVerdict(false, "", "structured data does not match schema"), nil
	}
	return codeVerdict(true, "structured data matches schema", ""), nil
}

func requireEOF(decoder *json.Decoder) error {
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("unexpected trailing JSON")
		}
		return err
	}
	return nil
}

func (v Verifier) verifyWithAI(ctx context.Context, postcondition Postcondition, snapshot Snapshot, data json.RawMessage) (Verdict, error) {
	if v.Model == nil {
		return Verdict{Pass: false, Reason: "required browser evidence is unavailable", Source: "code"}, nil
	}
	evidence := struct {
		Postcondition Postcondition   `json:"postcondition"`
		Snapshot      Snapshot        `json:"snapshot"`
		Data          json.RawMessage `json:"data,omitempty"`
	}{postcondition, snapshot, cappedRawMessage(data, maxVerifierEvidenceBytes)}
	input, err := json.Marshal(evidence)
	if err != nil {
		return Verdict{}, err
	}
	result, err := v.Model.Complete(ctx, ModelRequest{
		Phase:           "verifier",
		System:          verifierPrompt,
		Input:           string(input),
		MaxOutputTokens: 256,
	})
	if err != nil {
		return Verdict{}, fmt.Errorf("AI verifier: %w", err)
	}
	var answer struct {
		Pass   *bool  `json:"pass"`
		Reason string `json:"reason"`
	}
	decoder := json.NewDecoder(strings.NewReader(result.Text))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&answer); err != nil {
		return Verdict{}, fmt.Errorf("decode AI verifier result: %w", err)
	}
	if err := requireEOF(decoder); err != nil {
		return Verdict{}, fmt.Errorf("decode AI verifier result: %w", err)
	}
	answer.Reason = strings.TrimSpace(answer.Reason)
	if result.ToolCall != nil || answer.Pass == nil || answer.Reason == "" || len(answer.Reason) > maxVerifierReasonBytes {
		return Verdict{}, errors.New("AI verifier returned an invalid reason")
	}
	return Verdict{Pass: *answer.Pass, Reason: answer.Reason, Source: "ai"}, nil
}

func cappedRawMessage(raw json.RawMessage, limit int) json.RawMessage {
	if len(raw) == 0 || len(raw) > limit || !json.Valid(raw) {
		return nil
	}
	return raw
}
