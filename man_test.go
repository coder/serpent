package serpent_test

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	serpent "github.com/coder/serpent"
)

var updateGoldenFiles = flag.Bool("update", false, "update golden files")

func manSampleCommand() *serpent.Command {
	var (
		verbose bool
		url     serpent.URL
		name    string
		format  string
		timeout serpent.Duration
	)
	networking := &serpent.Group{
		Name:        "Networking",
		YAML:        "networking",
		Description: "Configure how the server listens.",
	}
	root := &serpent.Command{
		Use:   "demo",
		Short: "Demo is a sample CLI.",
		Long: "Demo shows how serpent renders man pages.\n" +
			"  - Start a server:\n\n" +
			"     $ demo server --http-address :8080\n\n" +
			".This line starts with a period and a back\\slash.\n\n" +
			"Non-ASCII text \u2014 like this \u26a0\ufe0f \u2014 is escaped.",
		Options: serpent.OptionSet{
			{
				Name:          "Verbose",
				Flag:          "verbose",
				FlagShorthand: "v",
				Env:           "DEMO_VERBOSE",
				Description:   "Print more output.",
				Value:         serpent.BoolOf(&verbose),
			},
			{
				Name:        "Secret",
				Flag:        "secret",
				Description: "Hidden options are not documented.",
				Hidden:      true,
				Value:       serpent.StringOf(&name),
			},
		},
	}
	server := &serpent.Command{
		Use:     "server [flags]",
		Short:   "Start the demo server.",
		Aliases: []string{"srv"},
		Options: serpent.OptionSet{
			{
				Name:        "Access URL",
				Flag:        "access-url",
				Env:         "DEMO_ACCESS_URL",
				YAML:        "accessURL",
				Description: "The URL that users use to reach the server.",
				Value:       &url,
			},
			{
				Name:        "Format",
				Flag:        "format",
				Description: "Output format.",
				Default:     "text",
				Value:       serpent.EnumOf(&format, "text", "json"),
			},
			{
				Name:        "Old Format",
				Flag:        "old-format",
				Description: "Output format.",
				Value:       serpent.StringOf(&format),
				UseInstead:  []serpent.Option{{Flag: "format"}},
			},
			{
				Name:        "Read Timeout",
				Env:         "DEMO_READ_TIMEOUT",
				YAML:        "readTimeout",
				Group:       networking,
				Description: "How long to wait for a request.\nSet to 0 to wait forever.",
				Default:     "30s",
				Value:       &timeout,
			},
		},
	}
	serverCreate := &serpent.Command{
		Use:   "create <name>",
		Short: "Create a server.",
	}
	hidden := &serpent.Command{
		Use:    "internal",
		Short:  "Hidden commands get no page.",
		Hidden: true,
	}
	old := &serpent.Command{
		Use:        "old",
		Short:      "An old command.",
		Deprecated: "Use \"demo server\" instead.",
	}
	server.AddSubcommands(serverCreate)
	root.AddSubcommands(server, hidden, old)
	return root
}

func TestWriteManual(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		golden  string
		sources serpent.ManSources
	}{
		{golden: "demo.manual-inline.1", sources: serpent.ManSourcesInline},
		{golden: "demo.manual-sections.1", sources: serpent.ManSourcesSections},
	} {
		t.Run(tc.golden, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer
			err := serpent.WriteManual(&buf, manSampleCommand(), serpent.ManOptions{
				Source:      "Demo v1.0.0",
				Manual:      "Demo Manual",
				Description: "Demo is a longer introduction that only the manual shows.",
				Sources:     tc.sources,
				Files: []serpent.ManFile{{
					Path:        "~/.config/demo",
					Description: "The demo configuration directory.",
				}},
			})
			require.NoError(t, err)
			got := buf.Bytes()

			golden := filepath.Join("testdata", "man", tc.golden)
			if *updateGoldenFiles {
				require.NoError(t, os.MkdirAll(filepath.Dir(golden), 0o755))
				require.NoError(t, os.WriteFile(golden, got, 0o600))
				return
			}
			want, err := os.ReadFile(golden)
			require.NoError(t, err, "run go test -run TestWriteManual -update to create golden files")
			require.Equal(t, string(want), string(got), "golden file %s is out of date; run go test -run TestWriteManual -update", golden)

			out := string(got)
			// Subcommands are listed by their own name, not their full name.
			require.Contains(t, out, "\n\\fBcreate\\fR\n")
			require.NotContains(t, out, "Hidden commands get no page.")
			if tc.sources == serpent.ManSourcesSections {
				require.Contains(t, out, "\n.SH ENVIRONMENT\n")
				require.Contains(t, out, "networking.readTimeout")
				require.NotContains(t, out, "Environment: ")
			} else {
				require.NotContains(t, out, "\n.SH ENVIRONMENT\n")
				require.Contains(t, out, "Environment: ")
			}
		})
	}
}

func TestWriteManual_Escaping(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	err := serpent.WriteManual(&buf, manSampleCommand(), serpent.ManOptions{})
	require.NoError(t, err)
	out := buf.String()
	// Lines from help text that start with a period must not become roff
	// requests, and backslashes must be escaped.
	require.Contains(t, out, "\n\\&.This line starts with a period and a back\\eslash.\n")
	// Flags use \- so they render as copyable ASCII hyphens.
	require.Contains(t, out, `\fB\-\-verbose\fR`)
	require.NotContains(t, out, "secret")
	// groff reads Latin-1, so non-ASCII runes use \[uXXXX] escapes.
	require.Contains(t, out, `Non\-ASCII text \[u2014] like this \[u26A0] \[u2014] is escaped.`)
}

func TestWriteManual_AliasesAndSummary(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	err := serpent.WriteManual(&buf, manSampleCommand(), serpent.ManOptions{Summary: "run the demo"})
	require.NoError(t, err)
	out := buf.String()
	require.Contains(t, out, ".SH NAME\ndemo \\- run the demo\n")
	// Each alias gets its own usage line.
	require.Contains(t, out, "\\fBdemo server\\fR [flags]\n.br\n\\fBdemo srv\\fR [flags]\n")
	require.NotContains(t, out, "ALIASES")
}
