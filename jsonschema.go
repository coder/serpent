package serpent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/pflag"
	"gopkg.in/yaml.v3"
)

const (
	jsonSchemaDraft  = "https://json-schema.org/draft/2020-12/schema"
	schemaKeySchema  = "$schema"
	schemaKeyID      = "$id"
	schemaKeyComment = "$comment"
)

// JSONSchemaOptions configures OptionSet.JSONSchema. Optional; by default it produces a
// schema with only the generated root keywords ($schema, type, properties and additionalProperties).
type JSONSchemaOptions struct {
	// Strict rejects unsupported types and unconstrained schemas.
	// Empty objects are reported as warnings and do not cause an error.
	Strict bool
	// Warn receives non-fatal generation and lint warnings synchronously.
	// If nil, warnings are ignored.
	Warn func(error)
	// Id displays as $id in schema, is where the schema can be downloaded from.
	ID string
	// Title is the human consumable friendly display name of the schema.
	Title string
	// Description is an optional field to supply for the schema.
	Description string
	// Comment displays as "$comment" in schema, is an optional field to supply.
	Comment string
	// Include filter function whether an option with a YAML key appears in the schema.
	Include func(opt Option) bool
	// Annotate is called for each included option after the built-in keywords are set.
	// It may add, change or delete keywords in schema.
	Annotate func(opt Option, path string, schema map[string]any) error
}

const (
	// SchemaKeywordEnv names the environment variable that sets an option.
	SchemaKeywordEnv = "x-env"
	// SchemaKeywordFlag names the long flag (without dashes) that sets an option.
	SchemaKeywordFlag = "x-flag"
	// SchemaKeywordUseInstead lists the replacements of a deprecated option
	SchemaKeywordUseInstead = "x-use-instead"
)

// JSONSchema describes YAML configuration using JSON Schema Draft 2020-12.
// Unconstrained loosely defined types produce an optional warning and a weaker schema unless Strict is set.
func (optSet OptionSet) JSONSchema(o JSONSchemaOptions) (map[string]any, error) {
	builder := new(schemaBuilder)
	root := schemaObject()
	root[schemaKeySchema] = jsonSchemaDraft
	if o.ID != "" {
		root[schemaKeyID] = o.ID
	}
	if o.Comment != "" {
		root[schemaKeyComment] = o.Comment
	}
	schemaMetadata(root, o.Title, o.Description)
	groups := map[string]map[string]any{}
	occupied := map[string]bool{}
	for _, opt := range optSet {
		if opt.YAML == "" || (o.Include != nil && !o.Include(opt)) {
			continue
		}
		var ancestry []*Group
		seen := map[*Group]bool{}
		for g := opt.Group; g != nil; g = g.Parent {
			if seen[g] {
				return nil, fmt.Errorf("option %q: cyclic group ancestry", opt.Name)
			}
			seen[g] = true
			if g.YAML == "" {
				return nil, fmt.Errorf("option %q: group YAML name is empty", opt.Name)
			}
			ancestry = append(ancestry, g)
		}
		slices.Reverse(ancestry)
		parent := root
		var keys []string
		for _, g := range ancestry {
			keys = append(keys, g.YAML)
			path := strings.Join(keys, ".")
			if occupied[path] {
				return nil, fmt.Errorf("option/group collision at %q", path)
			}
			child := groups[path]
			if child == nil {
				child = schemaObject()
				schemaMetadata(child, g.Name, g.Description)
				parent["properties"].(map[string]any)[g.YAML] = child
				groups[path] = child
			}
			parent = child
		}
		path := strings.Join(append(keys, opt.YAML), ".")
		if occupied[path] || groups[path] != nil {
			return nil, fmt.Errorf("duplicate option or group path %q", path)
		}
		occupied[path] = true
		value, err := schemaUnwrap(opt.Value)
		if err != nil {
			return nil, fmt.Errorf("option %q: %w", path, err)
		}
		schema, fresh := builder.schemaValue(value, path)
		schemaMetadata(schema, opt.Name, opt.Description)
		schemaOptionKeywords(schema, opt)
		if opt.Default != "" && fresh != nil {
			decoded, err := schemaDefault(fresh, opt.Default)
			if err != nil {
				return nil, fmt.Errorf("default for %q: %w", path, err)
			}
			schema["default"] = decoded
		}
		if o.Annotate != nil {
			if err := o.Annotate(opt, path, schema); err != nil {
				return nil, fmt.Errorf("annotate %q: %w", path, err)
			}
		}
		parent["properties"].(map[string]any)[opt.YAML] = schema
	}
	if len(builder.uses) > 0 {
		root[schemaKeyDefs] = builder.defs()
	}
	var failures []error
	for _, warning := range builder.warnings {
		if o.Strict {
			failures = append(failures, warning)
		} else if o.Warn != nil {
			o.Warn(warning)
		}
	}
	for _, issue := range LintJSONSchema(root) {
		if o.Strict && issue.Kind != SchemaIssueEmptyObject {
			failures = append(failures, issue)
		} else if o.Warn != nil {
			o.Warn(issue)
		}
	}
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	return root, nil
}

// MarshalJSONSchema returns the JSONSchema document as indented JSON with a
// trailing newline. Object keys are sorted and HTML characters are not
// escaped, so the output is stable and suitable for committing or publishing.
func (optSet OptionSet) MarshalJSONSchema(o JSONSchemaOptions) ([]byte, error) {
	schema, err := optSet.JSONSchema(o)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(schema); err != nil {
		return nil, fmt.Errorf("encode JSON Schema: %w", err)
	}
	return buf.Bytes(), nil
}

func schemaDefault(fresh pflag.Value, def string) (any, error) {
	if err := fresh.Set(def); err != nil {
		return nil, err
	}
	doc, err := yaml.Marshal(fresh)
	if err != nil {
		return nil, err
	}
	var decoded any
	if err := yaml.Unmarshal(doc, &decoded); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(decoded)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return nil, err
	}
	return decoded, nil
}

type schemaBuilder struct {
	warnings []error
	uses     map[string]bool
}

func schemaObject() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
}

func schemaMetadata(s map[string]any, title, description string) {
	if title != "" {
		s["title"] = title
	}
	if description != "" {
		s["description"] = description
	}
}

// schemaOptionKeywords adds the deprecation and x- keywords that describe how
// an option is set outside the config file.
func schemaOptionKeywords(s map[string]any, opt Option) {
	if opt.Env != "" {
		s[SchemaKeywordEnv] = opt.Env
	}
	if opt.Flag != "" {
		s[SchemaKeywordFlag] = opt.Flag
	}
	if len(opt.UseInstead) == 0 {
		return
	}
	s["deprecated"] = true
	var replacements []string
	for _, replacement := range opt.UseInstead {
		if path := replacement.YAMLPath(); path != "" {
			replacements = append(replacements, path)
		} else if replacement.Flag != "" {
			replacements = append(replacements, "--"+replacement.Flag)
		}
	}
	if len(replacements) > 0 {
		s[SchemaKeywordUseInstead] = replacements
	}
}
