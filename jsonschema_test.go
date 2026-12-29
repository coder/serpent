package serpent_test

import (
	"flag"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/coder/serpent"
)

var updateGoldenSchemas = flag.Bool("update", false, "rewrite golden JSON Schema fixtures from generator output")

// Check the decoder side of the examples, including known schema differences.
func TestJSONSchemaFixtures_SerpentVerdict(t *testing.T) {
	t.Parallel()
	for _, tc := range schemaCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			load := func(doc string) error { return loadWithSerpent(tc.options(), []byte(doc)) }
			require.NoError(t, load(tc.valid), tc.valid)
			require.Error(t, load(tc.invalid), tc.invalid)
			if tc.serpentOnly != "" {
				require.NoError(t, load(tc.serpentOnly), tc.serpentOnly)
			}
			if tc.schemaOnly != "" {
				require.Error(t, load(tc.schemaOnly), tc.schemaOnly)
			}

		})
	}
}

// TestJSONSchema_Golden requires the generator to reproduce the reviewed
// golden schemas byte for byte. Run with -update to rewrite them.
func TestJSONSchema_Golden(t *testing.T) {
	t.Parallel()

	for _, tc := range schemaCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			schema, err := tc.options().JSONSchema(serpent.JSONSchemaOptions{})
			require.NoError(t, err)
			strict, err := tc.options().JSONSchema(serpent.JSONSchemaOptions{Strict: true})
			require.NoError(t, err)
			require.Equal(t, schema, strict)
			require.Empty(t, serpent.LintJSONSchema(strict))
			got, err := tc.options().MarshalJSONSchema(serpent.JSONSchemaOptions{})
			require.NoError(t, err)
			require.Equal(t, marshalSchemaForGolden(t, schema), got)

			if *updateGoldenSchemas {
				require.NoError(t, os.WriteFile(goldenSchemaPath(tc.name), got, 0o600))
				return
			}
			want, err := os.ReadFile(goldenSchemaPath(tc.name))
			require.NoError(t, err)
			require.Equal(t, string(want), string(got))
		})
	}
}
