package serpent_test

import (
	"encoding/json"
	"net/netip"
	"strings"
	"testing"

	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"

	serpent "github.com/coder/serpent"
)

func TestFormatValues_Set(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		value   func() pflag.Value
		accept  []string
		reject  []string
		display map[string]string
	}{
		{
			name:    "uuid",
			value:   func() pflag.Value { return new(serpent.UUID) },
			accept:  []string{"123e4567-e89b-12d3-a456-426614174000"},
			reject:  []string{"", "123e4567e89b12d3a456426614174000", "{123e4567-e89b-12d3-a456-426614174000}", "123e4567-e89b-12d3-a456-42661417400g", "123e4567+e89b-12d3-a456-426614174000"},
			display: map[string]string{"123E4567-E89B-12D3-A456-426614174000": "123e4567-e89b-12d3-a456-426614174000"},
		},
		{
			name:   "email",
			value:  func() pflag.Value { return new(serpent.Email) },
			accept: []string{"admin@example.com", "a+b@sub.example.com"},
			reject: []string{"", "admin", "Admin <admin@example.com>", "<admin@example.com>"},
		},
		{
			name:    "ip",
			value:   func() pflag.Value { return new(serpent.IP) },
			accept:  []string{"10.0.0.1", "::1"},
			reject:  []string{"", "256.0.0.1", "01.2.3.4", "fe80::1%eth0", "example.com"},
			display: map[string]string{"0:0:0:0:0:0:0:1": "::1"},
		},
		{
			name:   "cidr",
			value:  func() pflag.Value { return new(serpent.CIDR) },
			accept: []string{"10.0.0.0/8", "fd00::/8"},
			reject: []string{"", "10.0.0.0", "10.0.0.0/33", "fd00::/129"},
		},
		{
			name:   "hostname",
			value:  func() pflag.Value { return new(serpent.Hostname) },
			accept: []string{"localhost", "coder.example.com", "a-b.c1", strings.Repeat("a", 63)},
			reject: []string{"", "-a.com", "a-.com", "a..com", "example.com.", "under_score.com", strings.Repeat("a", 64), strings.Repeat("a.", 127) + "aa"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, v := range tc.accept {
				value := tc.value()
				require.NoError(t, value.Set(v), v)
				require.Equal(t, v, value.String())
			}
			for _, v := range tc.reject {
				require.Error(t, tc.value().Set(v), v)
			}
			for input, want := range tc.display {
				value := tc.value()
				require.NoError(t, value.Set(input))
				require.Equal(t, want, value.String())
			}
		})
	}
}

func TestFormatValues_Zero(t *testing.T) {
	t.Parallel()
	require.Empty(t, new(serpent.IP).String())
	require.Empty(t, new(serpent.CIDR).String())
	require.Equal(t, "00000000-0000-0000-0000-000000000000", new(serpent.UUID).String())
}

func TestFormatValues_JSON(t *testing.T) {
	t.Parallel()
	var (
		id     [16]byte
		addr   netip.Addr
		prefix netip.Prefix
	)
	opts := serpent.OptionSet{
		{Name: "ID", Value: serpent.UUIDOf(&id)},
		{Name: "Addr", Value: serpent.IPOf(&addr)},
		{Name: "Prefix", Value: serpent.CIDROf(&prefix)},
	}
	unset, err := json.Marshal(opts)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(unset, &opts))

	require.NoError(t, opts[0].Value.Set("123e4567-e89b-12d3-a456-426614174000"))
	require.NoError(t, opts[1].Value.Set("10.0.0.1"))
	require.NoError(t, opts[2].Value.Set("10.0.0.0/8"))
	set, err := json.Marshal(opts)
	require.NoError(t, err)

	var (
		gotID     [16]byte
		gotAddr   netip.Addr
		gotPrefix netip.Prefix
	)
	decoded := serpent.OptionSet{
		{Name: "ID", Value: serpent.UUIDOf(&gotID)},
		{Name: "Addr", Value: serpent.IPOf(&gotAddr)},
		{Name: "Prefix", Value: serpent.CIDROf(&gotPrefix)},
	}
	require.NoError(t, json.Unmarshal(set, &decoded))
	require.Equal(t, id, gotID)
	require.Equal(t, netip.MustParseAddr("10.0.0.1"), gotAddr)
	require.Equal(t, netip.MustParsePrefix("10.0.0.0/8"), gotPrefix)
}
