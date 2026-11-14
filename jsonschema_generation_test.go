package serpent_test

import (
	"bytes"
	"log"
	"testing"
	"time"

	"github.com/coder/serpent"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"
)

func TestJSONSchema_PreservesState(t *testing.T) {
	t.Parallel()
	count := serpent.Int64(42)
	choices := []string{"debug", "info"}
	level := "info"
	group := &serpent.Group{Name: "Server", YAML: "server"}
	opts := serpent.OptionSet{
		{Name: "Count", YAML: "count", Group: group, Default: "7", ValueSource: serpent.ValueSourceFlag,
			Value: serpent.Validate(serpent.Validate(&count, func(*serpent.Int64) error { panic("validator executed") }), func(*serpent.Validator[*serpent.Int64]) error { panic("outer validator executed") })},
		{Name: "Level", YAML: "level", Value: serpent.EnumOf(&level, choices...)},
		{Name: "Dynamic", YAML: "dynamic", Value: new(serpent.String), DefaultFn: func() string { panic("dynamic default executed") }},
	}
	first, err := opts.JSONSchema()
	require.NoError(t, err)
	original := marshalSchemaForGolden(t, first)
	props := first["properties"].(map[string]any)
	server := props["server"].(map[string]any)
	countSchema := server["properties"].(map[string]any)["count"].(map[string]any)
	require.Equal(t, float64(7), countSchema["default"])
	require.NotContains(t, props["dynamic"], "default")
	countSchema["default"] = 99
	server["title"] = "changed"
	props["level"].(map[string]any)["enum"].([]string)[0] = "changed"
	second, err := opts.JSONSchema()
	require.NoError(t, err)
	require.Equal(t, original, marshalSchemaForGolden(t, second))
	require.Equal(t, serpent.Int64(42), count)
	require.Equal(t, serpent.ValueSourceFlag, opts[0].ValueSource)
	require.Equal(t, "7", opts[0].Default)
	require.Equal(t, "Server", group.Name)
	require.Equal(t, "info", level)
	require.Equal(t, []string{"debug", "info"}, opts[1].Value.(*serpent.Enum).Choices)
}

func TestJSONSchema_Regexp(t *testing.T) {
	t.Parallel()
	opts := serpent.OptionSet{{YAML: "filter", Value: new(serpent.Regexp)}}
	generated, err := opts.JSONSchema()
	require.NoError(t, err)
	filter := generated["properties"].(map[string]any)["filter"].(map[string]any)
	require.NotContains(t, filter, "format")
	require.Equal(t, []string{"string", "null"}, filter["type"])
}

func TestJSONSchema_StructuredValues(t *testing.T) {
	t.Parallel()
	// Use an exported inline type, as YAML ignores unexported embedded fields.
	type Inline struct {
		Enabled bool `yaml:"enabled"`
	}
	type Config struct {
		Inline      `yaml:",inline"`
		Labels      map[string][]string `yaml:"labels"`
		Port        *int                `yaml:"port,omitempty"`
		Pair        [2]int              `yaml:"pair"`
		DisplayName string              `json:"different"`
		Ignored     string              `yaml:"-"`
	}
	opts := serpent.OptionSet{{YAML: "config", Value: new(serpent.Struct[Config])}}
	generated, err := opts.JSONSchema()
	require.NoError(t, err)
	sch, err := compileSchema(t, marshalSchemaForGolden(t, generated))
	require.NoError(t, err)
	for _, doc := range []string{
		`config: {enabled: true, labels: {team: [a, b]}, port: 8080, pair: [1, 2], displayname: example}`,
		`config: {labels: null, port: null}`,
		`config: {labels: {team: null}}`,
	} {
		require.NoError(t, validateWithSchema(t, sch, []byte(doc)), doc)
	}
	for _, doc := range []string{
		`config: {labels: {team: [1]}}`,
		`config: {port: wrong}`,
		`config: {pair: [1]}`,
		`config: {pair: [1, 2, 3]}`,
		`config: {different: example}`,
		`config: {ignored: example}`,
	} {
		require.Error(t, validateWithSchema(t, sch, []byte(doc)), doc)
	}
}

type schemaWrapper struct{ value pflag.Value }

func (w *schemaWrapper) Set(string) error        { panic("Set executed") }
func (w *schemaWrapper) String() string          { return "custom" }
func (w *schemaWrapper) Type() string            { return "custom" }
func (w *schemaWrapper) Underlying() pflag.Value { return w.value }

type schemaUnknown string

func (*schemaUnknown) Set(string) error { panic("unsupported Set executed") }
func (*schemaUnknown) String() string   { return "custom" }
func (*schemaUnknown) Type() string     { return "custom" }

func TestJSONSchema_InvalidDefinitions(t *testing.T) {
	t.Parallel()
	cyclicGroup := &serpent.Group{YAML: "server"}
	cyclicGroup.Parent = cyclicGroup
	cyclicWrapper := &schemaWrapper{}
	cyclicWrapper.value = cyclicWrapper
	cases := map[string]serpent.OptionSet{
		"nil":               {{YAML: "value"}},
		"typed nil":         {{YAML: "value", Value: (*serpent.String)(nil)}},
		"duplicate":         {{YAML: "value", Value: new(serpent.String)}, {YAML: "value", Value: new(serpent.Bool)}},
		"collision":         {{YAML: "server", Value: new(serpent.String)}, {YAML: "value", Group: &serpent.Group{YAML: "server"}, Value: new(serpent.String)}},
		"reverse collision": {{YAML: "value", Group: &serpent.Group{YAML: "server"}, Value: new(serpent.String)}, {YAML: "server", Value: new(serpent.String)}},
		"empty group":       {{YAML: "value", Group: &serpent.Group{}, Value: new(serpent.String)}},
		"group cycle":       {{YAML: "value", Group: cyclicGroup, Value: new(serpent.String)}},
		"wrapper cycle":     {{YAML: "value", Value: cyclicWrapper}},
		"invalid default":   {{YAML: "value", Default: "invalid", Value: new(serpent.Int64)}},
	}
	for name, opts := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := opts.JSONSchema()
			require.Error(t, err)
		})
	}
}

func TestJSONSchema_UnsupportedWarnings(t *testing.T) {
	var warnings bytes.Buffer
	writer := log.Writer()
	log.SetOutput(&warnings)
	defer log.SetOutput(writer)
	type Recursive struct {
		Next *Recursive `yaml:"next"`
	}
	opts := serpent.OptionSet{
		{Name: "Custom", YAML: "custom", Default: "unused", Value: new(schemaUnknown)},
		{YAML: "recursive", Value: new(serpent.Struct[Recursive])},
	}
	generated, err := opts.JSONSchema()
	require.NoError(t, err)
	require.Contains(t, warnings.String(), "custom")
	require.Contains(t, warnings.String(), "schemaUnknown")
	require.Contains(t, warnings.String(), "recursive.next")
	props := generated["properties"].(map[string]any)
	require.Equal(t, map[string]any{"title": "Custom"}, props["custom"])
	sch, err := compileSchema(t, marshalSchemaForGolden(t, generated))
	require.NoError(t, err)
	require.NoError(t, validateWithSchema(t, sch, []byte(`custom: [anything, 1]`)))
}

func TestJSONSchema_TextAndInlineMap(t *testing.T) {
	t.Parallel()
	type Config struct {
		At    *time.Time     `yaml:"at"`
		Extra map[string]int `yaml:",inline"`
	}
	generated, err := (serpent.OptionSet{{YAML: "config", Value: new(serpent.Struct[Config])}}).JSONSchema()
	require.NoError(t, err)
	sch, err := compileSchema(t, marshalSchemaForGolden(t, generated))
	require.NoError(t, err)
	require.NoError(t, validateWithSchema(t, sch, []byte(`config: {at: null, count: 1}`)))
	require.NoError(t, validateWithSchema(t, sch, []byte(`config: {at: "2026-11-13T00:00:00Z"}`)))
	require.Error(t, validateWithSchema(t, sch, []byte(`config: {at: 1}`)))
	require.Error(t, validateWithSchema(t, sch, []byte(`config: {count: wrong}`)))
}
