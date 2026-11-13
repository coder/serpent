// Package coder_test checks serpent against coder/coder's real server options.
// It runs only in a go.work that includes a coder/coder checkout; see
// `make compat-coder`.
package coder_test

import (
	"bytes"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/coder/coder/v2/codersdk"
	"github.com/coder/serpent"
)

const (
	coderDirEnv        = "CODER_DIR"
	snapshotDir        = "../../testdata/compat/coder"
	userConfigsDir     = snapshotDir + "/configs"
	goldenSnapshot     = "server-config.golden.yaml"
	defaultsSnapshot   = "server-defaults.yaml"
	sourceSnapshot     = "source.txt"
	coderGoldenRelPath = "cli/testdata/server-config.yaml.golden"
	// coder's golden test replaces the machine-specific cache dir with a
	// placeholder that YAML parses as a sequence.
	cacheDirPlaceholder = "[cache dir]"
	cacheDirValue       = "/var/cache/coder"
)

var updateSnapshots = flag.Bool("update", false, "rewrite testdata/compat/coder snapshots from the coder checkout")

func coderDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv(coderDirEnv)
	if dir == "" {
		t.Skipf("%s is not set; run via `make compat-coder`", coderDirEnv)
	}
	return dir
}

func serverOptions() serpent.OptionSet {
	var dv codersdk.DeploymentValues
	return dv.Options()
}

func loadYAML(t *testing.T, doc []byte) error {
	t.Helper()
	var n yaml.Node
	require.NoError(t, yaml.Unmarshal(doc, &n))
	opts := serverOptions()
	return opts.UnmarshalYAML(&n)
}

func requireLoads(t *testing.T, doc []byte) {
	t.Helper()
	err := loadYAML(t, doc)
	for _, ye := range serpent.YAMLErrors(err) {
		t.Errorf("line %d col %d %s: %v", ye.Line, ye.Column, ye.Path, ye)
	}
	require.NoError(t, err)
}

func checkSnapshot(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join(snapshotDir, name)
	if *updateSnapshots {
		require.NoError(t, os.WriteFile(path, got, 0o600))
		return
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err, "missing snapshot; run `make compat-coder COMPAT_FLAGS=-update`")
	require.Equal(t, string(want), string(got), "snapshot %s is stale; run `make compat-coder COMPAT_FLAGS=-update`", name)
}

func TestSnapshotSource(t *testing.T) {
	t.Parallel()
	dir := coderDir(t)
	if !*updateSnapshots {
		t.Skip("source revision is only recorded with -update")
	}
	rev, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(snapshotDir, sourceSnapshot), append([]byte("coder/coder "), rev...), 0o600))
}

func TestServerGoldenConfigLoads(t *testing.T) {
	t.Parallel()
	golden, err := os.ReadFile(filepath.Join(coderDir(t), coderGoldenRelPath))
	require.NoError(t, err)
	golden = bytes.ReplaceAll(golden, []byte(cacheDirPlaceholder), []byte(cacheDirValue))

	checkSnapshot(t, goldenSnapshot, golden)
	requireLoads(t, golden)
}

func TestServerDefaultsRoundTrip(t *testing.T) {
	t.Parallel()
	coderDir(t)
	opts := serverOptions()
	require.NoError(t, opts.SetDefaults())
	node, err := opts.MarshalYAML()
	require.NoError(t, err)
	doc, err := yaml.Marshal(node)
	require.NoError(t, err)

	checkSnapshot(t, defaultsSnapshot, doc)
	requireLoads(t, doc)
}

func TestServerUserConfigsLoad(t *testing.T) {
	t.Parallel()
	coderDir(t)
	entries, err := os.ReadDir(userConfigsDir)
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	for _, e := range entries {
		t.Run(e.Name(), func(t *testing.T) {
			t.Parallel()
			doc, err := os.ReadFile(filepath.Join(userConfigsDir, e.Name()))
			require.NoError(t, err)
			requireLoads(t, doc)
		})
	}
}

// TestServerValidatorsApplyToYAML covers the fix for config values bypassing
// serpent.Validate, using a real coder validator.
func TestServerValidatorsApplyToYAML(t *testing.T) {
	t.Parallel()
	coderDir(t)

	err := loadYAML(t, []byte("pgConnMaxOpen: 0\nbogusKey: 1\n"))
	yerrs := serpent.YAMLErrors(err)
	require.Len(t, yerrs, 2, "all errors are reported: %v", err)
	require.Equal(t, "pgConnMaxOpen", yerrs[0].Path)
	require.Equal(t, 1, yerrs[0].Line)
	require.True(t, strings.Contains(yerrs[0].Error(), "must be greater than zero"), yerrs[0].Error())
	require.Equal(t, "bogusKey", yerrs[1].Path)

	require.NoError(t, loadYAML(t, []byte("pgConnMaxOpen: 25\n")))
}
