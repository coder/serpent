package serpent_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"
	"golang.org/x/xerrors"
	"gopkg.in/yaml.v3"

	"github.com/coder/serpent"
)

func TestOptionSet_YAML(t *testing.T) {
	t.Parallel()

	t.Run("RequireKey", func(t *testing.T) {
		t.Parallel()
		var workspaceName serpent.String
		os := serpent.OptionSet{
			serpent.Option{
				Name:    "Workspace Name",
				Value:   &workspaceName,
				Default: "billie",
			},
		}

		node, err := os.MarshalYAML()
		require.NoError(t, err)
		require.Len(t, node.(*yaml.Node).Content, 0)
	})

	t.Run("SimpleString", func(t *testing.T) {
		t.Parallel()

		var workspaceName serpent.String

		os := serpent.OptionSet{
			serpent.Option{
				Name:        "Workspace Name",
				Value:       &workspaceName,
				Default:     "billie",
				Description: "The workspace's name.",
				Group:       &serpent.Group{YAML: "names"},
				YAML:        "workspaceName",
			},
		}

		err := os.SetDefaults()
		require.NoError(t, err)

		n, err := os.MarshalYAML()
		require.NoError(t, err)
		// Visually inspect for now.
		byt, err := yaml.Marshal(n)
		require.NoError(t, err)
		t.Logf("Raw YAML:\n%s", string(byt))
	})
}

func TestOptionSet_YAMLUnknownOptions(t *testing.T) {
	t.Parallel()
	os := serpent.OptionSet{
		{
			Name:        "Workspace Name",
			Default:     "billie",
			Description: "The workspace's name.",
			YAML:        "workspaceName",
			Value:       new(serpent.String),
		},
	}

	const yamlDoc = `something: else`
	err := yaml.Unmarshal([]byte(yamlDoc), &os)
	require.Error(t, err)
	require.Empty(t, os[0].Value.String())

	os[0].YAML = "something"

	err = yaml.Unmarshal([]byte(yamlDoc), &os)
	require.NoError(t, err)

	require.Equal(t, "else", os[0].Value.String())
}

// TestOptionSet_YAMLIsomorphism tests that the YAML representations of an
// OptionSet converts to the same OptionSet when read back in.
func TestOptionSet_YAMLIsomorphism(t *testing.T) {
	t.Parallel()
	// This is used to form a generic.
	//nolint:unused
	type kid struct {
		Name string `yaml:"name"`
		Age  int    `yaml:"age"`
	}

	for _, tc := range []struct {
		name      string
		os        serpent.OptionSet
		zeroValue func() pflag.Value
	}{
		{
			name: "SimpleString",
			os: serpent.OptionSet{
				{
					Name:        "Workspace Name",
					Default:     "billie",
					Description: "The workspace's name.",
					Group:       &serpent.Group{YAML: "names"},
					YAML:        "workspaceName",
				},
			},
			zeroValue: func() pflag.Value {
				return serpent.StringOf(new(string))
			},
		},
		{
			name: "Array",
			os: serpent.OptionSet{
				{
					YAML:    "names",
					Default: "jill,jack,joan",
				},
			},
			zeroValue: func() pflag.Value {
				return serpent.StringArrayOf(&[]string{})
			},
		},
		{
			name: "ComplexObject",
			os: serpent.OptionSet{
				{
					YAML: "kids",
					Default: `- name: jill
  age: 12
- name: jack
  age: 13`,
				},
			},
			zeroValue: func() pflag.Value {
				return &serpent.Struct[[]kid]{}
			},
		},
		{
			name: "DeepGroup",
			os: serpent.OptionSet{
				{
					YAML:    "names",
					Default: "jill,jack,joan",
					Group:   &serpent.Group{YAML: "kids", Parent: &serpent.Group{YAML: "family"}},
				},
			},
			zeroValue: func() pflag.Value {
				return serpent.StringArrayOf(&[]string{})
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// Set initial values.
			for i := range tc.os {
				tc.os[i].Value = tc.zeroValue()
			}
			err := tc.os.SetDefaults()
			require.NoError(t, err)

			y, err := tc.os.MarshalYAML()
			require.NoError(t, err)

			toByt, err := yaml.Marshal(y)
			require.NoError(t, err)

			t.Logf("Raw YAML:\n%s", string(toByt))

			var y2 yaml.Node
			err = yaml.Unmarshal(toByt, &y2)
			require.NoError(t, err)

			os2 := slices.Clone(tc.os)
			for i := range os2 {
				os2[i].Value = tc.zeroValue()
				os2[i].ValueSource = serpent.ValueSourceNone
			}

			// os2 values should be zeroed whereas tc.os should be
			// set to defaults.
			// This check makes sure we aren't mixing pointers.
			require.NotEqual(t, tc.os, os2)
			err = os2.UnmarshalYAML(&y2)
			require.NoError(t, err)

			want := tc.os
			for i := range want {
				want[i].ValueSource = serpent.ValueSourceYAML
			}

			require.Equal(t, tc.os, os2)
		})
	}
}

func TestOptionSet_YAMLErrors(t *testing.T) {
	t.Parallel()

	const doc = `count: abc
bogus: 1
server:
  address: [x]
  nope: 2
enabled: maybe
`
	type position struct {
		path   string
		line   int
		column int
	}
	want := []position{
		{path: "count", line: 1, column: 8},
		{path: "bogus", line: 2, column: 1},
		{path: "server.address", line: 4, column: 12},
		{path: "server.nope", line: 5, column: 3},
		{path: "enabled", line: 6, column: 10},
	}

	newOptions := func() serpent.OptionSet {
		server := &serpent.Group{Name: "Server", YAML: "server"}
		return serpent.OptionSet{
			{Name: "Enabled", YAML: "enabled", Value: new(serpent.Bool)},
			{Name: "Address", YAML: "address", Group: server, Value: new(serpent.String)},
			{Name: "Count", YAML: "count", Value: new(serpent.Int64)},
		}
	}

	const runs = 50
	for range runs {
		var n yaml.Node
		require.NoError(t, yaml.Unmarshal([]byte(doc), &n))
		opts := newOptions()
		err := opts.UnmarshalYAML(&n)
		require.Error(t, err)

		yerrs := serpent.YAMLErrors(err)
		got := make([]position, 0, len(yerrs))
		for _, ye := range yerrs {
			got = append(got, position{path: ye.Path, line: ye.Line, column: ye.Column})
		}
		require.Equal(t, want, got)

		require.True(t, strings.HasPrefix(yerrs[0].Error(), `setting "count": `), yerrs[0].Error())
		require.Equal(t, `unknown option "bogus"`, yerrs[1].Error())
		require.Equal(t, `unknown option "server.nope"`, yerrs[3].Error())
	}
}

func TestYAMLErrors_Unwrapping(t *testing.T) {
	t.Parallel()

	require.Nil(t, serpent.YAMLErrors(nil))
	require.Nil(t, serpent.YAMLErrors(errors.New("plain")))

	var port int64
	opts := serpent.OptionSet{{Name: "Port", YAML: "port", Value: serpent.Validate(serpent.Int64Of(&port), func(*serpent.Int64) error {
		return errYAMLTestSentinel
	})}}
	var n yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte("port: 1\n"), &n))
	err := xerrors.Errorf("applying yaml: %w", opts.UnmarshalYAML(&n))

	yerrs := serpent.YAMLErrors(err)
	require.Len(t, yerrs, 1)
	require.Equal(t, "port", yerrs[0].Path)
	require.ErrorIs(t, err, errYAMLTestSentinel)
}

var errYAMLTestSentinel = errors.New("sentinel")
