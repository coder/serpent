package serpent

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSchemaNullable(t *testing.T) {
	t.Parallel()
	original := map[string]any{"type": "string", "title": "Example"}
	nullable := schemaNullable(original)
	require.Equal(t, "string", original["type"])
	require.Equal(t, map[string]any{"type": []string{"string", "null"}, "title": "Example"}, nullable)
}

func TestSchemaDefault(t *testing.T) {
	t.Parallel()
	_, err := schemaDefault(new(Float64), "NaN")
	require.ErrorContains(t, err, "unsupported value")
}

func TestSchemaStruct(t *testing.T) {
	t.Parallel()
	type fields struct {
		DisplayName string
		Count       int  `yaml:"total,omitempty"`
		Hidden      bool `yaml:"-"`
		private     bool
	}
	type config struct {
		Fields fields          `yaml:",inline"`
		Extras map[string]bool `yaml:",inline"`
	}
	b := new(schemaBuilder)
	got := b.schemaReflect(reflect.TypeFor[config](), "config", map[reflect.Type]bool{})
	require.Empty(t, b.warnings)
	require.Equal(t, map[string]any{
		"displayname": map[string]any{"type": "string"},
		"total":       map[string]any{"type": "integer"},
	}, got["properties"])
	require.Equal(t, map[string]any{"type": "boolean"}, got["additionalProperties"])

	for name, value := range map[string]any{
		"duplicate": struct {
			A int `yaml:"x"`
			B int `yaml:"x"`
		}{},
		"inline collision": struct {
			Total  int
			Fields fields `yaml:",inline"`
		}{},
		"inline scalar": struct {
			Value int `yaml:",inline"`
		}{},
	} {
		t.Run(name, func(t *testing.T) {
			b := new(schemaBuilder)
			got := b.schemaReflect(reflect.TypeOf(value), "config", map[reflect.Type]bool{})
			require.Empty(t, got)
			require.Len(t, b.warnings, 1)
			require.ErrorContains(t, b.warnings[0], `"config"`)
		})
	}
}
