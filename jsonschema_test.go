package serpent_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/coder/serpent"
)

const (
	schemaFixtureRoot = "testdata/jsonschema"
	schemaGoldenFile  = "schema.golden.json"
	fixtureReasonTag  = "# reason:"
	schemaResourceURL = "mem:///schema.json"
)

var updateGoldenSchemas = flag.Bool("update", false, "rewrite golden JSON Schema fixtures from generator output")

// fixtureCategory describes the expected verdicts for every config document
// in a fixture subdirectory.
type fixtureCategory struct {
	dir            string
	serpentAccepts bool
	schemaAccepts  bool
	requiresReason bool
}

var fixtureCategories = []fixtureCategory{
	{dir: "valid", serpentAccepts: true, schemaAccepts: true},
	{dir: "invalid", serpentAccepts: false, schemaAccepts: false},
	// The schema is intentionally stricter than serpent's lenient parsing.
	{dir: "divergent", serpentAccepts: true, schemaAccepts: false, requiresReason: true},
	// serpent performs semantic checks that JSON Schema cannot express.
	{dir: "permissive", serpentAccepts: false, schemaAccepts: true, requiresReason: true},
}

type schemaKid struct {
	Name string `yaml:"name"`
	Age  int    `yaml:"age"`
}

type schemaCase struct {
	name string
	// options returns a fresh OptionSet with unshared values on every call.
	options func() serpent.OptionSet
	// unloadableDefaultsReason is set when serpent cannot load the config it
	// writes for its own unset values via MarshalYAML.
	unloadableDefaultsReason string
}

var errPortNotPositive = errors.New("port must be positive")

func schemaCases() []schemaCase {
	return []schemaCase{
		{
			name: "scalars",
			options: func() serpent.OptionSet {
				return serpent.OptionSet{
					{Name: "Name", Description: "Display name.", YAML: "name", Value: new(serpent.String)},
					{Name: "Count", YAML: "count", Value: new(serpent.Int64)},
					{Name: "Ratio", YAML: "ratio", Value: new(serpent.Float64)},
					{Name: "Enabled", YAML: "enabled", Value: new(serpent.Bool)},
				}
			},
		},
		{
			name:                     "arrays",
			unloadableDefaultsReason: "EnumArray has no MarshalYAML, so its Go struct fields are written as a mapping.",
			options: func() serpent.OptionSet {
				return serpent.OptionSet{
					{Name: "Names", YAML: "names", Value: new(serpent.StringArray)},
					{Name: "Levels", YAML: "levels", Value: serpent.EnumArrayOf(new([]string), "debug", "info")},
				}
			},
		},
		{
			name:                     "enum",
			unloadableDefaultsReason: "an unset Enum is written as null, which is not one of its choices.",
			options: func() serpent.OptionSet {
				return serpent.OptionSet{
					{Name: "Level", YAML: "level", Value: serpent.EnumOf(new(string), "debug", "info", "warn")},
				}
			},
		},
		{
			name: "duration",
			options: func() serpent.OptionSet {
				return serpent.OptionSet{
					{Name: "Timeout", YAML: "timeout", Value: new(serpent.Duration)},
				}
			},
		},
		{
			name:                     "network",
			unloadableDefaultsReason: "an unset HostPort is written as null, and HostPort.Set rejects an empty value.",
			options: func() serpent.OptionSet {
				return serpent.OptionSet{
					{Name: "Endpoint", YAML: "endpoint", Value: serpent.URLOf(new(url.URL))},
					{Name: "Listen", YAML: "listen", Value: new(serpent.HostPort)},
					{Name: "Filter", YAML: "filter", Value: new(serpent.Regexp)},
				}
			},
		},
		{
			name: "struct",
			options: func() serpent.OptionSet {
				return serpent.OptionSet{
					{Name: "Kids", YAML: "kids", Value: new(serpent.Struct[[]schemaKid])},
				}
			},
		},
		{
			name: "groups",
			options: func() serpent.OptionSet {
				server := &serpent.Group{Name: "Server", YAML: "server", Description: "Server settings."}
				tls := &serpent.Group{Name: "TLS", YAML: "tls", Parent: server}
				return serpent.OptionSet{
					{Name: "Verbose", YAML: "verbose", Value: new(serpent.Bool)},
					{Name: "Address", YAML: "address", Group: server, Value: new(serpent.String)},
					{Name: "Cert File", YAML: "certFile", Group: tls, Value: new(serpent.String)},
				}
			},
		},
		{
			name: "metadata",
			options: func() serpent.OptionSet {
				return serpent.OptionSet{
					{
						Name:        "Port",
						Description: "Port to listen on.",
						Flag:        "port",
						Env:         "APP_PORT",
						YAML:        "port",
						Default:     "8080",
						Value: serpent.Validate(new(serpent.Int64), func(v *serpent.Int64) error {
							if v.Value() <= 0 {
								return errPortNotPositive
							}
							return nil
						}),
					},
					{Name: "Old Port", YAML: "oldPort", UseInstead: []serpent.Option{{Name: "Port"}}, Value: new(serpent.Int64)},
					{Name: "Secret Mode", YAML: "secretMode", Hidden: true, Default: "true", Value: new(serpent.Bool)},
					{Name: "Tags", YAML: "tags", Default: "a,b", Value: new(serpent.StringArray)},
					{Name: "Flag Only", Flag: "flag-only", Value: new(serpent.String)},
				}
			},
		},
	}
}

type fixtureDoc struct {
	path     string
	category fixtureCategory
	content  []byte
}

func loadFixtureDocs(t *testing.T, caseName string) []fixtureDoc {
	t.Helper()
	var docs []fixtureDoc
	for _, cat := range fixtureCategories {
		dir := filepath.Join(schemaFixtureRoot, caseName, cat.dir)
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		require.NoError(t, err)
		for _, e := range entries {
			ext := filepath.Ext(e.Name())
			if e.IsDir() || (ext != ".yaml" && ext != ".json") {
				continue
			}
			path := filepath.Join(dir, e.Name())
			content, err := os.ReadFile(path)
			require.NoError(t, err)
			docs = append(docs, fixtureDoc{path: path, category: cat, content: content})
		}
	}
	return docs
}

// loadWithSerpent applies a config document the same way Invocation.run does
// for a YAMLConfigPath option. JSON documents take the same path because JSON
// is a subset of YAML.
func loadWithSerpent(opts serpent.OptionSet, doc []byte) error {
	var n yaml.Node
	if err := yaml.Unmarshal(doc, &n); err != nil {
		return err
	}
	return opts.UnmarshalYAML(&n)
}

func TestJSONSchemaFixtures_Layout(t *testing.T) {
	t.Parallel()

	var caseNames []string
	for _, tc := range schemaCases() {
		caseNames = append(caseNames, tc.name)
	}

	entries, err := os.ReadDir(schemaFixtureRoot)
	require.NoError(t, err)
	for _, e := range entries {
		if e.IsDir() {
			require.Contains(t, caseNames, e.Name(), "fixture directory has no matching schema case")
		}
	}

	for _, tc := range schemaCases() {
		docs := loadFixtureDocs(t, tc.name)
		require.True(t, slices.ContainsFunc(docs, func(d fixtureDoc) bool { return d.category.dir == "valid" }),
			"case %q needs at least one valid fixture", tc.name)
		require.True(t, slices.ContainsFunc(docs, func(d fixtureDoc) bool { return d.category.dir == "invalid" }),
			"case %q needs at least one invalid fixture", tc.name)
		for _, d := range docs {
			if d.category.requiresReason {
				require.True(t, bytes.HasPrefix(d.content, []byte(fixtureReasonTag)),
					"%s must start with %q explaining the divergence", d.path, fixtureReasonTag)
			}
		}
	}
}

// TestJSONSchemaFixtures_SerpentVerdict pins serpent's current config parsing
// behavior to the fixture corpus, independent of any schema.
func TestJSONSchemaFixtures_SerpentVerdict(t *testing.T) {
	t.Parallel()

	for _, tc := range schemaCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, d := range loadFixtureDocs(t, tc.name) {
				t.Run(strings.TrimPrefix(d.path, schemaFixtureRoot+"/"), func(t *testing.T) {
					t.Parallel()
					err := loadWithSerpent(tc.options(), d.content)
					if d.category.serpentAccepts {
						require.NoError(t, err, "serpent should accept this document")
					} else {
						require.Error(t, err, "serpent should reject this document")
					}
				})
			}
		})
	}
}

func goldenSchemaPath(caseName string) string {
	return filepath.Join(schemaFixtureRoot, caseName, schemaGoldenFile)
}

// compileSchema compiles a JSON Schema document. The compiler validates the
// document against its draft's metaschema.
func compileSchema(t *testing.T, schemaDoc []byte) (*jsonschema.Schema, error) {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaDoc))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	if err := c.AddResource(schemaResourceURL, doc); err != nil {
		return nil, err
	}
	return c.Compile(schemaResourceURL)
}

// validateWithSchema decodes a YAML or JSON config document into the JSON data
// model and validates it.
func validateWithSchema(t *testing.T, sch *jsonschema.Schema, doc []byte) error {
	t.Helper()
	var decoded any
	require.NoError(t, yaml.Unmarshal(doc, &decoded))
	asJSON, err := json.Marshal(decoded)
	require.NoError(t, err)
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(asJSON))
	require.NoError(t, err)
	return sch.Validate(inst)
}

func TestJSONSchemaFixtures_CompilerRejectsInvalidSchema(t *testing.T) {
	t.Parallel()
	_, err := compileSchema(t, []byte(`{"$schema": "https://json-schema.org/draft/2020-12/schema", "type": 5}`))
	require.Error(t, err, "metaschema validation must be active for golden checks to mean anything")
}

// TestJSONSchemaFixtures_GoldenVerdict checks that every reviewed golden schema
// is a valid 2020-12 schema and classifies the fixture corpus as expected.
func TestJSONSchemaFixtures_GoldenVerdict(t *testing.T) {
	t.Parallel()

	for _, tc := range schemaCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			golden, err := os.ReadFile(goldenSchemaPath(tc.name))
			require.NoError(t, err)
			sch, err := compileSchema(t, golden)
			require.NoError(t, err)

			for _, d := range loadFixtureDocs(t, tc.name) {
				t.Run(strings.TrimPrefix(d.path, schemaFixtureRoot+"/"), func(t *testing.T) {
					t.Parallel()
					err := validateWithSchema(t, sch, d.content)
					if d.category.schemaAccepts {
						require.NoError(t, err, "schema should accept this document")
					} else {
						require.Error(t, err, "schema should reject this document")
					}
				})
			}
		})
	}
}

func marshalSchemaForGolden(t *testing.T, schema any) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	require.NoError(t, enc.Encode(schema))
	return buf.Bytes()
}

// optionSetSchemaGenerator is the API the generator must provide. Asserting it
// at runtime keeps the fixture tests runnable before the generator exists.
type optionSetSchemaGenerator interface {
	JSONSchema() (map[string]any, error)
}

// TestJSONSchema_Golden requires the generator to reproduce the reviewed
// golden schemas byte for byte. Run with -update to rewrite them.
func TestJSONSchema_Golden(t *testing.T) {
	t.Parallel()

	for _, tc := range schemaCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gen, ok := any(tc.options()).(optionSetSchemaGenerator)
			require.True(t, ok, "serpent.OptionSet must implement JSONSchema() (map[string]any, error)")

			schema, err := gen.JSONSchema()
			require.NoError(t, err)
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

// TestJSONSchemaFixtures_DefaultsRoundTrip checks that serpent and the golden
// schema agree on the config serpent writes for its own defaults (MarshalYAML).
func TestJSONSchemaFixtures_DefaultsRoundTrip(t *testing.T) {
	t.Parallel()

	for _, tc := range schemaCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			opts := tc.options()
			require.NoError(t, opts.SetDefaults())
			node, err := opts.MarshalYAML()
			require.NoError(t, err)
			doc, err := yaml.Marshal(node)
			require.NoError(t, err)

			golden, err := os.ReadFile(goldenSchemaPath(tc.name))
			require.NoError(t, err)
			sch, err := compileSchema(t, golden)
			require.NoError(t, err)

			serpentErr := loadWithSerpent(tc.options(), doc)
			schemaErr := validateWithSchema(t, sch, doc)
			if tc.unloadableDefaultsReason != "" {
				require.Error(t, serpentErr, "serpent now loads its own output; clear unloadableDefaultsReason:\n%s", doc)
				require.Error(t, schemaErr, "schema accepts output serpent rejects:\n%s", doc)
				return
			}
			require.NoError(t, serpentErr, "serpent rejects its own output:\n%s", doc)
			require.NoError(t, schemaErr, "schema rejects serpent output:\n%s", doc)
		})
	}
}
