package serpent_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/santhosh-tekuri/jsonschema/v6/kind"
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

const expectedErrorsExt = ".errors"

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

type schemaStructFormats struct {
	Timeout  time.Duration    `yaml:"timeout"`
	Interval serpent.Duration `yaml:"interval"`
	At       time.Time        `yaml:"at"`
	Network  *netip.Prefix    `yaml:"network"`
	Addr     *netip.Addr      `yaml:"addr"`
	Endpoint *serpent.URL     `yaml:"endpoint"`
	ID       serpent.UUID     `yaml:"id"`
	Host     serpent.Hostname `yaml:"host"`
}

type schemaCase struct {
	name string
	// assertFormat makes the compiled schema enforce "format" instead of
	// treating it as an annotation.
	assertFormat bool
	// options returns a fresh OptionSet with unshared values on every call.
	options func() serpent.OptionSet
	// unloadableDefaultsReason the reason serpent cannot load the config it would need default values to MarshalYAML.
	unloadableDefaultsReason map[string]string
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
			name: "arrays",
			options: func() serpent.OptionSet {
				return serpent.OptionSet{
					{Name: "Names", YAML: "names", Value: new(serpent.StringArray)},
					{Name: "Levels", YAML: "levels", Value: serpent.EnumArrayOf(new([]string), "debug", "info")},
				}
			},
		},
		{
			name:                     "enum",
			unloadableDefaultsReason: map[string]string{"level": "an unset Enum is not one of its choices"},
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
			unloadableDefaultsReason: map[string]string{"listen": "HostPort rejects an empty value"},
			options: func() serpent.OptionSet {
				return serpent.OptionSet{
					{Name: "Endpoint", YAML: "endpoint", Value: serpent.URLOf(new(url.URL))},
					{Name: "Listen", YAML: "listen", Value: new(serpent.HostPort)},
					{Name: "Filter", YAML: "filter", Value: new(serpent.Regexp)},
				}
			},
		},
		{
			name:         "formats",
			assertFormat: true,
			unloadableDefaultsReason: map[string]string{
				"contact": "Email rejects an empty value",
				"bind":    "IP rejects an empty value",
				"network": "CIDR rejects an empty value",
				"host":    "Hostname rejects an empty value",
			},
			options: func() serpent.OptionSet {
				return serpent.OptionSet{
					{Name: "ID", YAML: "id", Value: new(serpent.UUID)},
					{Name: "Contact", YAML: "contact", Value: new(serpent.Email)},
					{Name: "Bind", YAML: "bind", Value: new(serpent.IP)},
					{Name: "Network", YAML: "network", Value: new(serpent.CIDR)},
					{Name: "Host", YAML: "host", Value: new(serpent.Hostname)},
				}
			},
		},
		{
			name:         "structformats",
			assertFormat: true,
			unloadableDefaultsReason: map[string]string{
				"config": "a zero Hostname field marshals as \"\", which Hostname rejects",
			},
			options: func() serpent.OptionSet {
				return serpent.OptionSet{
					{Name: "Config", YAML: "config", Value: new(serpent.Struct[schemaStructFormats])},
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
					{Name: "Old Port", YAML: "oldPort", Env: "APP_OLD_PORT", UseInstead: []serpent.Option{{Name: "Port", Flag: "port", YAML: "port"}}, Value: new(serpent.Int64)},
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

func TestJSONSchemaFixtures_NoOrphanExpectedErrors(t *testing.T) {
	t.Parallel()
	sidecars, err := filepath.Glob(filepath.Join(schemaFixtureRoot, "*", "*", "*"+expectedErrorsExt))
	require.NoError(t, err)
	for _, sc := range sidecars {
		_, err := os.Stat(strings.TrimSuffix(sc, expectedErrorsExt))
		require.NoError(t, err, "%s has no matching fixture", sc)
		require.Equal(t, "invalid", filepath.Base(filepath.Dir(sc)), "%s must live in invalid/", sc)
	}
}

func expectedErrorPaths(t *testing.T, d fixtureDoc) []string {
	t.Helper()
	content, err := os.ReadFile(d.path + expectedErrorsExt)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	require.NoError(t, err)
	paths := strings.Fields(string(content))
	require.NotEmpty(t, paths, "empty diagnostic expectations: %s", d.path)
	return sortedUnique(paths)
}

// A missing sidecar leaves rejection mandatory but does not constrain diagnostics.
func expectedErrorPathsForInvalid(t *testing.T, d fixtureDoc) []string {
	t.Helper()
	if d.category.dir != "invalid" {
		return nil
	}
	return expectedErrorPaths(t, d)
}

func sortedUnique(ss []string) []string {
	out := slices.Clone(ss)
	slices.Sort(out)
	return slices.Compact(out)
}

// serpentErrorPaths returns the YAML path of every error serpent reported. It
// uses the public diagnostic API without constraining error wrapping.
func serpentErrorPaths(t *testing.T, err error) []string {
	t.Helper()
	yerrs := serpent.YAMLErrors(err)
	require.NotEmpty(t, yerrs, "expected YAML diagnostics: %v", err)
	paths := make([]string, 0, len(yerrs))
	for _, ye := range yerrs {
		paths = append(paths, ye.Path)
	}
	return sortedUnique(paths)
}

// schemaErrorPaths returns the option or unknown-key path of every leaf
// schema violation. Violations inside an option's value (e.g. a Struct
// element) are attributed to the option, matching serpent.
func schemaErrorPaths(t *testing.T, err error, optionPaths []string) []string {
	t.Helper()
	var verr *jsonschema.ValidationError
	require.ErrorAs(t, err, &verr)

	var paths []string
	var walk func(*jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) > 0 {
			for _, c := range e.Causes {
				walk(c)
			}
			return
		}
		if ap, ok := e.ErrorKind.(*kind.AdditionalProperties); ok {
			for _, prop := range ap.Properties {
				paths = append(paths, strings.Join(append(slices.Clone(e.InstanceLocation), prop), "."))
			}
			return
		}
		paths = append(paths, attributeToOption(e.InstanceLocation, optionPaths))
	}
	walk(verr)
	return sortedUnique(paths)
}

func attributeToOption(location []string, optionPaths []string) string {
	for i := 1; i <= len(location); i++ {
		prefix := strings.Join(location[:i], ".")
		if slices.Contains(optionPaths, prefix) {
			return prefix
		}
	}
	return strings.Join(location, ".")
}

func yamlOptionPaths(opts serpent.OptionSet) []string {
	var paths []string
	for _, o := range opts {
		if p := o.YAMLPath(); p != "" {
			paths = append(paths, p)
		}
	}
	return paths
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
						return
					}
					require.Error(t, err, "serpent should reject this document")
					if paths := expectedErrorPathsForInvalid(t, d); paths != nil {
						require.Equal(t, paths, serpentErrorPaths(t, err), "serpent error paths")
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
	return compileSchemaWith(t, schemaDoc, false)
}

func compileSchemaWith(t *testing.T, schemaDoc []byte, assertFormat bool) (*jsonschema.Schema, error) {
	t.Helper()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaDoc))
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	if assertFormat {
		c.AssertFormat()
	}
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

// TestJSONSchemaFixtures_GeneratedVerdict checks that every generated schema is valid and classifies correctly.
func TestJSONSchemaFixtures_GeneratedVerdict(t *testing.T) {
	t.Parallel()

	for _, tc := range schemaCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			generated, err := tc.options().JSONSchema(serpent.JSONSchemaOptions{})
			require.NoError(t, err)
			sch, err := compileSchemaWith(t, marshalSchemaForGolden(t, generated), tc.assertFormat)
			require.NoError(t, err)

			for _, d := range loadFixtureDocs(t, tc.name) {
				t.Run(strings.TrimPrefix(d.path, schemaFixtureRoot+"/"), func(t *testing.T) {
					t.Parallel()
					err := validateWithSchema(t, sch, d.content)
					if d.category.schemaAccepts {
						require.NoError(t, err, "schema should accept this document")
						return
					}
					require.Error(t, err, "schema should reject this document")
					if paths := expectedErrorPathsForInvalid(t, d); paths != nil {
						optionPaths := yamlOptionPaths(tc.options())
						require.Equal(t, paths, schemaErrorPaths(t, err, optionPaths), "schema error paths")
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

// TestJSONSchema_Golden requires the generator to reproduce the reviewed
// golden schemas byte for byte. Run with -update to rewrite them.
func TestJSONSchema_Golden(t *testing.T) {
	t.Parallel()

	for _, tc := range schemaCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			schema, err := tc.options().JSONSchema(serpent.JSONSchemaOptions{})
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

// TestJSONSchemaFixtures_DefaultsRoundTrip checks, one option at a time, that
// serpent and the generated schema agree on the config serpent writes for its own
// defaults (MarshalYAML). Checking options separately keeps one unloadable
// option from masking a schema that rejects another.
func TestJSONSchemaFixtures_DefaultsRoundTrip(t *testing.T) {
	t.Parallel()

	for _, tc := range schemaCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			generated, err := tc.options().JSONSchema(serpent.JSONSchemaOptions{})
			require.NoError(t, err)
			sch, err := compileSchemaWith(t, marshalSchemaForGolden(t, generated), tc.assertFormat)
			require.NoError(t, err)

			opts := tc.options()
			require.NoError(t, opts.SetDefaults())
			for _, opt := range opts {
				path := opt.YAMLPath()
				if path == "" {
					continue
				}
				t.Run(path, func(t *testing.T) {
					single := serpent.OptionSet{opt}
					node, err := single.MarshalYAML()
					require.NoError(t, err)
					doc, err := yaml.Marshal(node)
					require.NoError(t, err)

					serpentErr := loadWithSerpent(tc.options(), doc)
					schemaErr := validateWithSchema(t, sch, doc)
					if reason := tc.unloadableDefaultsReason[path]; reason != "" {
						require.Error(t, serpentErr, "serpent now loads its own output; clear unloadableDefaultsReason:\n%s", doc)
						require.Error(t, schemaErr, "schema accepts output serpent rejects:\n%s", doc)
						return
					}
					require.NoError(t, serpentErr, "serpent rejects its own output:\n%s", doc)
					require.NoError(t, schemaErr, "schema rejects serpent output:\n%s", doc)
				})
			}
		})
	}
}
