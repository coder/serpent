package serpent_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"path/filepath"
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

// Each factory returns fresh values because YAML decoding mutates them.
type schemaCase struct {
	name                    string
	options                 func() serpent.OptionSet
	valid, invalid          string
	serpentOnly, schemaOnly string // Optional examples where the two disagree.
}

func schemaCases() []schemaCase {
	return []schemaCase{
		{
			name: "scalars", options: scalarOptions, valid: "name:", invalid: "enabled: null",
			serpentOnly: "enabled:", // Empty values differ from explicit null.
		},
		{
			name: "arrays", options: arrayOptions, valid: "levels: [debug, info]", invalid: "levels: [trace]",
			serpentOnly: "levels: debug,info", // CSV input.
		},
		{
			name: "enum", options: enumOptions, valid: "level: info", invalid: "level: trace",
			serpentOnly: "level: INFO", // Case-insensitive lookup.
		},
		{
			name: "duration", options: durationOptions, valid: "timeout: 1w2d", invalid: "timeout: 30",
			serpentOnly: "timeout: -5m", schemaOnly: "timeout: 99999999999999999999h", // The pattern excludes signs but cannot detect overflow.
		},
		{
			name: "network", options: networkOptions, valid: `listen: "[::1]:443"`, invalid: "listen: localhost",
			schemaOnly: `filter: "("`, // RE2 syntax is unchecked.
		},
		{name: "formats", options: formatOptions, valid: "network: 10.0.0.0/8", invalid: "network: 10.0.0.0/33"},
		{name: "structformats", options: structFormatOptions, valid: "config: {interval: 2d}", invalid: "config: {timeout: 2d}"},
		{
			name: "struct", options: structOptions, valid: "kids: [{age: 12}]", invalid: "kids: [{age: old}]",
			serpentOnly: "kids: [{pet: dog}]", // yaml.v3 ignores unknown fields.
		},
		{name: "groups", options: groupOptions, valid: "server: {tls: {certFile: cert.pem}}", invalid: "address: localhost"},
		{
			name: "metadata", options: metadataOptions, valid: "port: 8080", invalid: "flag-only: x",
			schemaOnly: "port: -1", // Custom validators are opaque.
		},
	}
}

func scalarOptions() serpent.OptionSet {
	return serpent.OptionSet{
		{Name: "Name", Description: "Display name.", YAML: "name", Value: new(serpent.String)},
		{Name: "Count", YAML: "count", Value: new(serpent.Int64)},
		{Name: "Ratio", YAML: "ratio", Value: new(serpent.Float64)},
		{Name: "Enabled", YAML: "enabled", Value: new(serpent.Bool)},
	}
}

func arrayOptions() serpent.OptionSet {
	return serpent.OptionSet{
		{Name: "Names", YAML: "names", Value: new(serpent.StringArray)},
		{Name: "Levels", YAML: "levels", Value: serpent.EnumArrayOf(new([]string), "debug", "info")},
	}
}

func enumOptions() serpent.OptionSet {
	return serpent.OptionSet{
		{Name: "Level", YAML: "level", Value: serpent.EnumOf(new(string), "debug", "info", "warn")},
	}
}

func durationOptions() serpent.OptionSet {
	return serpent.OptionSet{
		{Name: "Timeout", YAML: "timeout", Value: new(serpent.Duration)},
	}
}

func networkOptions() serpent.OptionSet {
	return serpent.OptionSet{
		{Name: "Endpoint", YAML: "endpoint", Value: serpent.URLOf(new(url.URL))},
		{Name: "Listen", YAML: "listen", Value: new(serpent.HostPort)},
		{Name: "Filter", YAML: "filter", Value: new(serpent.Regexp)},
	}
}

func formatOptions() serpent.OptionSet {
	return serpent.OptionSet{
		{Name: "ID", YAML: "id", Value: new(serpent.UUID)},
		{Name: "Contact", YAML: "contact", Value: new(serpent.Email)},
		{Name: "Bind", YAML: "bind", Value: new(serpent.IP)},
		{Name: "Network", YAML: "network", Value: new(serpent.CIDR)},
		{Name: "Host", YAML: "host", Value: new(serpent.Hostname)},
	}
}

func structFormatOptions() serpent.OptionSet {
	return serpent.OptionSet{
		{Name: "Config", YAML: "config", Value: new(serpent.Struct[schemaStructFormats])},
	}
}

func structOptions() serpent.OptionSet {
	return serpent.OptionSet{
		{Name: "Kids", YAML: "kids", Value: new(serpent.Struct[[]schemaKid])},
	}
}

func groupOptions() serpent.OptionSet {
	server := &serpent.Group{Name: "Server", YAML: "server", Description: "Server settings."}
	tls := &serpent.Group{Name: "TLS", YAML: "tls", Parent: server}
	return serpent.OptionSet{
		{Name: "Verbose", YAML: "verbose", Value: new(serpent.Bool)},
		{Name: "Address", YAML: "address", Group: server, Value: new(serpent.String)},
		{Name: "Cert File", YAML: "certFile", Group: tls, Value: new(serpent.String)},
	}
}

func metadataOptions() serpent.OptionSet {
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
					return errors.New("port must be positive")
				}
				return nil
			}),
		},
		{Name: "Old Port", YAML: "oldPort", Env: "APP_OLD_PORT", UseInstead: []serpent.Option{{Name: "Port", Flag: "port", YAML: "port"}}, Value: new(serpent.Int64)},
		{Name: "Secret Mode", YAML: "secretMode", Hidden: true, Default: "true", Value: new(serpent.Bool)},
		{Name: "Tags", YAML: "tags", Default: "a,b", Value: new(serpent.StringArray)},
		{Name: "Flag Only", Flag: "flag-only", Value: new(serpent.String)},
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
