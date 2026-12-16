package serpent_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	serpent "github.com/coder/serpent"
)

func TestDuration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		input    string
		expected time.Duration
		wantErr  bool
	}{
		// Standard time.Duration formats (should still work)
		{
			name:     "Nanoseconds",
			input:    "100ns",
			expected: 100 * time.Nanosecond,
		},
		{
			name:     "Microseconds",
			input:    "100us",
			expected: 100 * time.Microsecond,
		},
		{
			name:     "Milliseconds",
			input:    "100ms",
			expected: 100 * time.Millisecond,
		},
		{
			name:     "Seconds",
			input:    "30s",
			expected: 30 * time.Second,
		},
		{
			name:     "Minutes",
			input:    "5m",
			expected: 5 * time.Minute,
		},
		{
			name:     "Hours",
			input:    "2h",
			expected: 2 * time.Hour,
		},
		{
			name:     "Combined",
			input:    "1h30m",
			expected: 90 * time.Minute,
		},
		// New formats with days and weeks support
		{
			name:     "Days",
			input:    "1d",
			expected: 24 * time.Hour,
		},
		{
			name:     "MultipleDays",
			input:    "7d",
			expected: 7 * 24 * time.Hour,
		},
		{
			name:     "Weeks",
			input:    "1w",
			expected: 7 * 24 * time.Hour,
		},
		{
			name:     "MultipleWeeks",
			input:    "2w",
			expected: 14 * 24 * time.Hour,
		},
		{
			name:     "CombinedWithDays",
			input:    "1d12h",
			expected: 36 * time.Hour,
		},
		{
			name:     "CombinedWithWeeks",
			input:    "1w2d",
			expected: (7 + 2) * 24 * time.Hour,
		},
		{
			name:     "ComplexCombination",
			input:    "2w3d4h5m6s",
			expected: (14+3)*24*time.Hour + 4*time.Hour + 5*time.Minute + 6*time.Second,
		},
		// Error cases
		{
			name:    "Invalid",
			input:   "invalid",
			wantErr: true,
		},
		{
			name:    "Empty",
			input:   "",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var d serpent.Duration
			err := d.Set(tt.input)

			if tt.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.expected, d.Value())

			// Verify String() returns a parseable value
			str := d.String()
			var d2 serpent.Duration
			err = d2.Set(str)
			require.NoError(t, err)
			require.Equal(t, d.Value(), d2.Value(), "String() should return a parseable value")
		})
	}
}

func TestDurationOf(t *testing.T) {
	t.Parallel()

	td := 5 * time.Minute
	d := serpent.DurationOf(&td)
	require.NotNil(t, d)
	require.Equal(t, td, d.Value())

	// Test modification through pointer
	newVal := 10 * time.Minute
	*d = serpent.Duration(newVal)
	require.Equal(t, newVal, time.Duration(td))
}

var errMustBePositive = errors.New("must be positive")

func positiveInt64(v *int64) *serpent.Validator[*serpent.Int64] {
	return serpent.Validate(serpent.Int64Of(v), func(i *serpent.Int64) error {
		if i.Value() <= 0 {
			return errMustBePositive
		}
		return nil
	})
}

func applyYAML(t *testing.T, opts serpent.OptionSet, doc string) error {
	t.Helper()
	var n yaml.Node
	require.NoError(t, yaml.Unmarshal([]byte(doc), &n))
	return opts.UnmarshalYAML(&n)
}

func TestValidator_YAML(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name          string
		doc           string
		want          int64
		wantValidator bool
		wantErr       bool
	}{
		{name: "Valid", doc: "port: 8080", want: 8080},
		{name: "RejectedByValidator", doc: "port: -1", wantErr: true, wantValidator: true},
		{name: "ZeroRejectedByValidator", doc: "port: 0", wantErr: true, wantValidator: true},
		{name: "Malformed", doc: "port: abc", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			port := int64(8080)
			opts := serpent.OptionSet{{Name: "Port", YAML: "port", Value: positiveInt64(&port)}}

			err := applyYAML(t, opts, tc.doc)
			switch {
			case tc.wantValidator:
				require.ErrorIs(t, err, errMustBePositive)
			case tc.wantErr:
				require.Error(t, err)
				require.NotErrorIs(t, err, errMustBePositive)
			default:
				require.NoError(t, err)
				require.Equal(t, tc.want, port)
			}
			if tc.wantErr {
				require.Equal(t, int64(8080), port)
				require.Equal(t, serpent.ValueSourceNone, opts[0].ValueSource)
				require.NoError(t, applyYAML(t, opts, "port: 9090"))
				require.Equal(t, int64(9090), port)
			}
			require.Equal(t, serpent.ValueSourceYAML, opts[0].ValueSource)
		})
	}
}

func TestValidator_YAMLDoesNotModifySharedSliceOnError(t *testing.T) {
	t.Parallel()

	backing := []string{"original", "tail"}
	values := backing[:1]
	rejected := errors.New("rejected slice")
	validator := serpent.Validate(serpent.StringArrayOf(&values), func(value *serpent.StringArray) error {
		if value.Value()[0] == "reject" {
			return rejected
		}
		return nil
	})

	require.ErrorIs(t, yaml.Unmarshal([]byte("[reject, overwritten]"), validator), rejected)
	require.Equal(t, []string{"original"}, values)
	require.Equal(t, []string{"original", "tail"}, backing)
	require.NoError(t, yaml.Unmarshal([]byte("[accepted, new]"), validator))
	require.Equal(t, []string{"accepted", "new"}, values)
	require.Equal(t, []string{"original", "tail"}, backing)
}

func TestOptionSet_YAMLCommitsValidOptions(t *testing.T) {
	t.Parallel()

	port := int64(8080)
	var host string
	opts := serpent.OptionSet{
		{Name: "Port", YAML: "port", Value: positiveInt64(&port)},
		{Name: "Host", YAML: "host", Value: serpent.StringOf(&host)},
	}
	err := applyYAML(t, opts, "unknown: true\nport: -1\nhost: localhost\n")
	require.ErrorIs(t, err, errMustBePositive)
	issues := serpent.YAMLErrors(err)
	require.Len(t, issues, 2)
	require.Equal(t, "unknown", issues[0].Path)
	require.Equal(t, "port", issues[1].Path)
	require.Equal(t, 2, issues[1].Line)
	require.Equal(t, int64(8080), port)
	require.Equal(t, serpent.ValueSourceNone, opts[0].ValueSource)
	require.Equal(t, "localhost", host)
	require.Equal(t, serpent.ValueSourceYAML, opts[1].ValueSource)
}

func TestEnumArray_YAML(t *testing.T) {
	t.Parallel()

	choices := []string{"debug", "info"}
	levelsOption := func(v *[]string) serpent.OptionSet {
		return serpent.OptionSet{{Name: "Levels", YAML: "levels", Value: serpent.EnumArrayOf(v, choices...)}}
	}

	for _, tc := range []struct {
		name        string
		initial     []string
		doc         string
		want        []string
		wantErr     bool
		errContains string
	}{
		{name: "Sequence", doc: "levels: [debug, info]", want: []string{"debug", "info"}},
		{name: "SequenceKeepsCase", doc: "levels: [DEBUG]", want: []string{"DEBUG"}},
		{name: "SequenceReplacesExisting", initial: []string{"info"}, doc: "levels: [debug]", want: []string{"debug"}},
		{name: "EmptySequence", initial: []string{"info"}, doc: "levels: []", want: nil},
		{name: "CSVScalar", doc: "levels: debug,info", want: []string{"debug", "info"}},
		{name: "CSVScalarWithInvalidChoice", initial: []string{"info"}, doc: "levels: debug,trace", wantErr: true, errContains: "invalid choice"},
		{name: "Null", doc: "levels:", want: nil},
		{name: "UnknownChoice", doc: "levels: [trace]", wantErr: true, errContains: "invalid choice"},
		{name: "Mapping", doc: "levels: {a: b}", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.initial
			opts := levelsOption(&got)
			err := applyYAML(t, opts, tc.doc)
			if tc.wantErr {
				require.Error(t, err)
				require.Equal(t, tc.initial, got)
				require.Equal(t, serpent.ValueSourceNone, opts[0].ValueSource)
				if tc.errContains != "" {
					require.ErrorContains(t, err, tc.errContains)
				}
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}

	t.Run("RoundTrip", func(t *testing.T) {
		t.Parallel()
		src := []string{"debug", "info"}
		opts := levelsOption(&src)
		node, err := opts.MarshalYAML()
		require.NoError(t, err)
		doc, err := yaml.Marshal(node)
		require.NoError(t, err)

		var dst []string
		require.NoError(t, applyYAML(t, levelsOption(&dst), string(doc)), "doc:\n%s", doc)
		require.Equal(t, src, dst)
	})
}
