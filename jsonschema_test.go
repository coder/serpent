package serpent_test

import (
	"flag"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/coder/serpent"
)

var updateGoldenSchemas = flag.Bool("update", false, "rewrite golden JSON Schema fixtures from generator output")

// TestJSONSchemaFixtures_SerpentVerdict pins serpent's current config parsing
// behavior to the fixture corpus, independent of any schema.
func TestJSONSchemaFixtures_SerpentVerdict(t *testing.T) {
	t.Parallel()

	for _, tc := range schemaCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var hasValid, hasInvalid bool
			for _, d := range tc.fixtures {
				switch d.verdict {
				case valid:
					hasValid = true
				case invalid:
					hasInvalid = true
				case divergent, permissive:
					require.NotEmpty(t, d.reason, d.name)
				default:
					t.Fatalf("unknown verdict %q for %s", d.verdict, d.name)
				}
				t.Run(string(d.verdict)+"/"+d.name, func(t *testing.T) {
					t.Parallel()
					err := loadWithSerpent(tc.options(), []byte(d.doc))
					if d.verdict == valid || d.verdict == divergent {
						require.NoError(t, err, d.reason)
						return
					}
					require.Error(t, err, d.reason)
					if d.errs != nil {
						require.Equal(t, d.errs, serpentErrorPaths(t, err))
					}
				})
			}
			require.True(t, hasValid && hasInvalid, "need valid and invalid documents")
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
			got := marshalSchemaForGolden(t, schema)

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
