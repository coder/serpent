package serpent_test

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/coder/serpent"
)

// compileGeneratedSchema checks the generated schema against the Draft 2020-12
// metaschema and enforces "format" so format defs are exercised.
func compileGeneratedSchema(t *testing.T, opts serpent.OptionSet) *jsonschema.Schema {
	t.Helper()
	generated, err := opts.JSONSchema(serpent.JSONSchemaOptions{})
	require.NoError(t, err)
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(marshalSchemaForGolden(t, generated)))
	require.NoError(t, err)
	const url = "mem:///schema.json"
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.AssertFormat()
	require.NoError(t, c.AddResource(url, doc))
	sch, err := c.Compile(url)
	require.NoError(t, err)
	return sch
}

// validateYAML validates a YAML or JSON config document in the JSON data model.
func validateYAML(t *testing.T, sch *jsonschema.Schema, doc string) error {
	t.Helper()
	var decoded any
	require.NoError(t, yaml.Unmarshal([]byte(doc), &decoded))
	asJSON, err := json.Marshal(decoded)
	require.NoError(t, err)
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(asJSON))
	require.NoError(t, err)
	return sch.Validate(inst)
}

// The schema side of TestJSONSchemaFixtures_SerpentVerdict: serpentOnly
// examples must be rejected and schemaOnly examples accepted.
func TestJSONSchemaFixtures_SchemaVerdict(t *testing.T) {
	t.Parallel()
	for _, tc := range schemaCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sch := compileGeneratedSchema(t, tc.options())
			require.NoError(t, validateYAML(t, sch, tc.valid), tc.valid)
			require.Error(t, validateYAML(t, sch, tc.invalid), tc.invalid)
			if tc.serpentOnly != "" {
				require.Error(t, validateYAML(t, sch, tc.serpentOnly), tc.serpentOnly)
			}
			if tc.schemaOnly != "" {
				require.NoError(t, validateYAML(t, sch, tc.schemaOnly), tc.schemaOnly)
			}
		})
	}
}

// TestJSONSchemaFixtures_DefaultsAgree checks, one option at a time, that the
// schema and serpent give the same verdict on the config serpent writes for
// its own defaults. Some zero values (an unset Enum or Hostname) are rejected
// by both, which is consistent.
func TestJSONSchemaFixtures_DefaultsAgree(t *testing.T) {
	t.Parallel()
	for _, tc := range schemaCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sch := compileGeneratedSchema(t, tc.options())
			opts := tc.options()
			require.NoError(t, opts.SetDefaults())
			for _, opt := range opts {
				if opt.YAMLPath() == "" {
					continue
				}
				single := serpent.OptionSet{opt}
				node, err := single.MarshalYAML()
				require.NoError(t, err)
				doc, err := yaml.Marshal(node)
				require.NoError(t, err)
				serpentErr := loadWithSerpent(tc.options(), doc)
				schemaErr := validateYAML(t, sch, string(doc))
				require.Equal(t, serpentErr == nil, schemaErr == nil,
					"serpent: %v\nschema: %v\ndoc:\n%s", serpentErr, schemaErr, doc)
			}
		})
	}
}

func TestJSONSchema_StructValidation(t *testing.T) {
	t.Parallel()
	// YAML ignores unexported embedded fields, so the inline type is exported.
	type Inline struct {
		Enabled bool `yaml:"enabled"`
	}
	type Config struct {
		Inline      `yaml:",inline"`
		Labels      map[string][]string `yaml:"labels"`
		Port        *int                `yaml:"port,omitempty"`
		Pair        [2]int              `yaml:"pair"`
		At          *time.Time          `yaml:"at"`
		DisplayName string              `json:"different"`
		Ignored     string              `yaml:"-"`
	}
	type Extra struct {
		Values map[string]int `yaml:",inline"`
	}
	config := compileGeneratedSchema(t, serpent.OptionSet{{YAML: "config", Value: new(serpent.Struct[Config])}})
	extra := compileGeneratedSchema(t, serpent.OptionSet{{YAML: "config", Value: new(serpent.Struct[Extra])}})

	for _, tc := range []struct {
		schema *jsonschema.Schema
		doc    string
		valid  bool
	}{
		{config, `config: {enabled: true, labels: {team: [a, b]}, port: 8080, pair: [1, 2], displayname: x}`, true},
		{config, `config: {labels: {team: null}, port: null, at: null}`, true},
		{config, `config: {at: "2026-11-13T00:00:00Z"}`, true},
		{config, `config: {labels: {team: [1]}}`, false},
		{config, `config: {port: wrong}`, false},
		{config, `config: {pair: [1]}`, false},
		{config, `config: {pair: [1, 2, 3]}`, false},
		{config, `config: {at: 1}`, false},
		{config, `config: {different: x}`, false},
		{config, `config: {ignored: x}`, false},
		{extra, `config: {count: 1}`, true},
		{extra, `config: {count: wrong}`, false},
	} {
		err := validateYAML(t, tc.schema, tc.doc)
		if tc.valid {
			require.NoError(t, err, tc.doc)
		} else {
			require.Error(t, err, tc.doc)
		}
	}
}
