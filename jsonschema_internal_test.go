package serpent

import (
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
	_, err := schemaDefault(new(Int64), "invalid")
	require.Error(t, err)
	_, err = schemaDefault(new(Float64), "NaN")
	require.ErrorContains(t, err, "unsupported value")
}
