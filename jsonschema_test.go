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
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/coder/serpent"
)

const (
	schemaFixtureRoot = "testdata/jsonschema"
	schemaGoldenFile  = "schema.golden.json"
)

var updateGoldenSchemas = flag.Bool("update", false, "rewrite golden JSON Schema fixtures from generator output")

type fixtureVerdict string

const (
	valid      fixtureVerdict = "valid"      // Both accept.
	invalid    fixtureVerdict = "invalid"    // Both reject.
	divergent  fixtureVerdict = "divergent"  // Only serpent accepts.
	permissive fixtureVerdict = "permissive" // Only the schema accepts.
)

type fixture struct {
	name    string
	verdict fixtureVerdict
	doc     string
	errs    []string // Exact YAML paths when specified.
	reason  string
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
	name     string
	fixtures []fixture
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
			fixtures: []fixture{
				{name: "empty_mapping", verdict: valid, doc: "{}"},
				{name: "full", verdict: valid, doc: `name: alice
count: 3
ratio: 0.5
enabled: true`},
				{name: "name_null", verdict: valid, doc: "name:"},
				{name: "negative_count", verdict: valid, doc: "count: -7"},
				{name: "ratio_integer", verdict: valid, doc: "ratio: 2"},
				{name: "count_fractional", verdict: invalid, doc: "count: 1.5", errs: []string{"count"}},
				{name: "count_sequence", verdict: invalid, doc: "count: [1]", errs: []string{"count"}},
				{name: "enabled_explicit_null", verdict: invalid, doc: "enabled: null", errs: []string{"enabled"}},
				{name: "many", verdict: invalid, doc: `name: alice
count: abc
ratio: half
enabled: maybe
other: 1`, errs: []string{"count", "enabled", "other", "ratio"}},
				{name: "enabled_empty", verdict: divergent, doc: "enabled:", reason: "Serpent distinguishes an empty value from explicit null. JSON Schema sees both as null."},
				{name: "integer_bool", verdict: divergent, doc: "enabled: 1", reason: "strconv.ParseBool accepts 1/0."},
				{name: "name_number", verdict: divergent, doc: "name: 123", reason: "String accepts any scalar text, including numbers."},
				{name: "quoted_bool", verdict: divergent, doc: `enabled: "true"`, reason: "serpent parses scalar text with strconv.ParseBool, so quoted \"true\" is accepted."},
				{name: "quoted_count", verdict: divergent, doc: `count: "3"`, reason: "serpent parses scalar text with strconv.ParseInt, so quoted numbers are accepted."},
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
			fixtures: []fixture{
				{name: "levels_sequence", verdict: valid, doc: "levels: [debug, info]"},
				{name: "names_empty", verdict: valid, doc: "names: []"},
				{name: "names_sequence", verdict: valid, doc: "names: [alice, bob]"},
				{name: "mappings", verdict: invalid, doc: "names: {a: b}\nlevels: {a: b}", errs: []string{"levels", "names"}},
				{name: "levels_explicit_null", verdict: invalid, doc: "levels: ~", errs: []string{"levels"}},
				{name: "levels_unknown_choice", verdict: invalid, doc: "levels: [trace]", errs: []string{"levels"}},
				{name: "levels_case", verdict: divergent, doc: "levels: [DEBUG]", reason: "EnumArray matches choices case-insensitively (strings.EqualFold)."},
				{name: "levels_csv", verdict: divergent, doc: "levels: debug,info", reason: "a scalar is parsed as CSV by EnumArray.Set."},
				{name: "levels_empty", verdict: divergent, doc: "levels:", reason: "Serpent distinguishes an empty value from explicit null. JSON Schema sees both as null."},
				{name: "names_csv", verdict: divergent, doc: "names: alice,bob", reason: "a scalar is parsed as CSV by StringArray.Set."},
				{name: "names_numbers", verdict: divergent, doc: "names: [1, 2]", reason: "yaml.v3 decodes numeric scalars into []string."},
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
			fixtures: []fixture{
				{name: "info", verdict: valid, doc: "level: info"},
				{name: "number", verdict: invalid, doc: "level: 5"},
				{name: "unknown_choice", verdict: invalid, doc: "level: trace", errs: []string{"level"}},
				{name: "uppercase", verdict: divergent, doc: "level: INFO", reason: "Enum.Set matches choices case-insensitively (strings.EqualFold)."},
			},
		},
		{
			name: "duration",
			options: func() serpent.OptionSet {
				return serpent.OptionSet{
					{Name: "Timeout", YAML: "timeout", Value: new(serpent.Duration)},
				}
			},
			fixtures: []fixture{
				{name: "compound", verdict: valid, doc: "timeout: 1h30m"},
				{name: "days", verdict: valid, doc: "timeout: 2d"},
				{name: "fractional", verdict: valid, doc: "timeout: 1.5h"},
				{name: "fractional_seconds", verdict: valid, doc: "timeout: 1.5s"},
				{name: "leading_dot", verdict: valid, doc: "timeout: .5s"},
				{name: "negative_zero", verdict: valid, doc: "timeout: -0"},
				{name: "seconds", verdict: valid, doc: "timeout: 30s"},
				{name: "trailing_dot", verdict: valid, doc: "timeout: 1.s"},
				{name: "weeks_days", verdict: valid, doc: "timeout: 1w2d"},
				{name: "zero", verdict: valid, doc: `timeout: "0"`},
				{name: "zero_unquoted", verdict: valid, doc: "timeout: 0"},
				{name: "bare_number", verdict: invalid, doc: "timeout: 30"},
				{name: "empty_string", verdict: invalid, doc: `timeout: ""`},
				{name: "word", verdict: invalid, doc: "timeout: soon", errs: []string{"timeout"}},
				{name: "greek_mu", verdict: divergent, doc: "timeout: 5μs", reason: "str2duration accepts μs (U+03BC); the schema pattern omits microsecond units."},
				{name: "micro_ascii", verdict: divergent, doc: "timeout: 5us", reason: "str2duration accepts us; the schema pattern omits microsecond units."},
				{name: "micro_sign", verdict: divergent, doc: "timeout: 5µs", reason: "str2duration accepts µs (U+00B5); the schema pattern omits microsecond units."},
				{name: "negative", verdict: divergent, doc: "timeout: -5m", reason: "time.ParseDuration accepts a sign; the schema pattern does not."},
				{name: "out_of_order", verdict: divergent, doc: "timeout: 30s1m", reason: "time.ParseDuration accepts units in any order; the schema pattern requires descending order."},
				{name: "overflow", verdict: permissive, doc: "timeout: 99999999999999999999h", reason: "the schema pattern cannot bound magnitude; this overflows int64 nanoseconds."},
				{name: "zero_float", verdict: permissive, doc: "timeout: 0.0", reason: "JSON Schema treats 0.0 as the integer 0, but serpent receives the text \"0.0\", which has no unit."},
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
			fixtures: []fixture{
				{name: "all", verdict: valid, doc: "endpoint: https://example.com/api\nlisten: 127.0.0.1:8080\nfilter: \"^foo.*$\""},
				{name: "go_inline_flags", verdict: valid, doc: `filter: "(?i)^admins$"`},
				{name: "ipv6", verdict: valid, doc: `listen: "[::1]:443"`},
				{name: "nulls", verdict: valid, doc: "endpoint:\nfilter:"},
				{name: "relative_url", verdict: valid, doc: "endpoint: /relative/path"},
				{name: "listen_bare_ipv6", verdict: invalid, doc: `listen: "::1:80"`, errs: []string{"listen"}},
				{name: "listen_empty", verdict: invalid, doc: `listen: ""`, errs: []string{"listen"}},
				{name: "listen_missing_port", verdict: invalid, doc: "listen: localhost", errs: []string{"listen"}},
				{name: "listen_number", verdict: invalid, doc: "listen: 8080", errs: []string{"listen"}},
				{name: "bad_regexp", verdict: permissive, doc: `filter: "("`, reason: "JSON Schema cannot check that a string is a valid RE2 expression."},
				{name: "bad_url", verdict: permissive, doc: `endpoint: "http://example.com/%zz"`, reason: "url.Parse rejects invalid percent-escapes; JSON Schema format is annotation-only."},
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
			fixtures: []fixture{
				{name: "all", verdict: valid, doc: `id: 123e4567-e89b-12d3-a456-426614174000
contact: admin@example.com
bind: 10.0.0.1
network: 10.0.0.0/8
host: coder.example.com`},
				{name: "ipv6", verdict: valid, doc: "bind: \"::1\"\nnetwork: \"fd00::/8\""},
				{name: "single_label", verdict: valid, doc: "host: localhost"},
				{name: "uuid_uppercase", verdict: valid, doc: "id: 123E4567-E89B-12D3-A456-426614174000"},
				{name: "malformed_formats", verdict: invalid, doc: `id: 123e4567e89b12d3a456426614174000
contact: not-an-email
bind: 256.0.0.1
network: 10.0.0.0/33
host: -bad.example.com`, errs: []string{"bind", "contact", "host", "id", "network"}},
				{name: "noncanonical", verdict: invalid, doc: "bind: 01.2.3.4\nnetwork: 10.0.0.0\nhost: example.com.", errs: []string{"bind", "host", "network"}},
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
			fixtures: []fixture{
				{name: "all", verdict: valid, doc: `config:
  timeout: 5s
  interval: 2d
  at: 2026-11-17T10:00:00Z
  network: 10.0.0.0/8
  addr: 10.0.0.1
  endpoint: https://example.com
  id: 123e4567-e89b-12d3-a456-426614174000
  host: example.com`},
				{name: "interval_days", verdict: valid, doc: "config:\n  interval: 2d"},
				{name: "nulls", verdict: valid, doc: `config:
  network:
  addr:
  endpoint:`},
				{name: "zero_durations", verdict: valid, doc: "config:\n  timeout: \"0\"\n  interval: 0"},
				{name: "id_word", verdict: invalid, doc: "config:\n  id: nope"},
				{name: "interval_word", verdict: invalid, doc: "config:\n  interval: soon"},
				{name: "network_missing_bits", verdict: invalid, doc: "config:\n  network: 10.0.0.0"},
				{name: "timeout_days", verdict: invalid, doc: "config:\n  timeout: 2d"},
				{name: "timeout_integer", verdict: invalid, doc: "config:\n  timeout: 0"},
				{name: "addr_empty", verdict: divergent, doc: "config:\n  addr: \"\"", reason: "netip.Addr.UnmarshalText accepts \"\" as the zero address; the ip def requires an address."},
			},
		},
		{
			name: "struct",
			options: func() serpent.OptionSet {
				return serpent.OptionSet{
					{Name: "Kids", YAML: "kids", Value: new(serpent.Struct[[]schemaKid])},
				}
			},
			fixtures: []fixture{
				{name: "empty_list", verdict: valid, doc: "kids: []"},
				{name: "kids", verdict: valid, doc: `kids:
  - name: jill
    age: 12
  - name: jack
    age: 13`},
				{name: "age_not_integer", verdict: invalid, doc: "kids:\n  - name: jill\n    age: old", errs: []string{"kids"}},
				{name: "age_quoted", verdict: invalid, doc: "kids:\n  - name: jill\n    age: \"12\"", errs: []string{"kids"}},
				{name: "scalar_becomes_empty", verdict: divergent, doc: "kids: notalist", reason: "Struct.UnmarshalYAML treats any node without children (including a scalar) as an empty slice."},
				{name: "unknown_field", verdict: divergent, doc: "kids:\n  - name: jill\n    pet: dog", reason: "yaml.v3 decodes structs non-strictly and ignores unknown fields."},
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
			fixtures: []fixture{
				{name: "empty_group", verdict: valid, doc: "server: {}"},
				{name: "nested", verdict: valid, doc: `verbose: true
server:
  address: ":8080"
  tls:
    certFile: /etc/cert.pem`},
				{name: "many_nested", verdict: invalid, doc: `verbose: maybe
server:
  address: [x]
  bogus: 1
  tls:
    certFile: {a: b}
    nope: true
extra: 1`, errs: []string{"extra", "server.address", "server.bogus", "server.tls.certFile", "server.tls.nope", "verbose"}},
				{name: "option_at_root", verdict: invalid, doc: `address: ":8080"`},
				{name: "group_null", verdict: divergent, doc: "server:", reason: "serpent drops group keys before checking for unknown options, so a null group value is silently ignored."},
				{name: "group_scalar", verdict: divergent, doc: "server: 5", reason: "serpent drops group keys before checking for unknown options, so a scalar group value is silently ignored."},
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
			fixtures: []fixture{
				{name: "all", verdict: valid, doc: `{"port": 9000, "oldPort": 1, "secretMode": false, "tags": ["x"]}`},
				{name: "port", verdict: valid, doc: "port: 8080"},
				{name: "bad_port_and_flag", verdict: invalid, doc: "port: abc\nflag-only: x", errs: []string{"flag-only", "port"}},
				{name: "port_quoted", verdict: invalid, doc: `port: "8080"`, errs: []string{"port"}},
				{name: "port_rejected_by_validator", verdict: permissive, doc: "port: -1", reason: "arbitrary serpent.Validate functions cannot be expressed in JSON Schema."},
			},
		},
	}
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

func goldenSchemaPath(caseName string) string {
	return filepath.Join(schemaFixtureRoot, caseName, schemaGoldenFile)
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
