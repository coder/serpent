# serpent

[![Go Reference](https://pkg.go.dev/badge/github.com/coder/serpent.svg)](https://pkg.go.dev/github.com/coder/serpent)

`serpent` is a Go CLI configuration framework based on [cobra](https://github.com/spf13/cobra) and used by [coder/coder](https://github.com/coder/coder).
It's designed for large-scale CLIs with dozens of commands and hundreds
of options. If you're building a small, self-contained tool, go with
cobra.

![help example](./example/help.png)

When compared to cobra, serpent strives for:

* Better default help output inspired by the Go toolchain
* Greater flexibility in accepting options that span across multiple sources
* Composition via middleware
* Testability (e.g. OS Stdout and Stderr is only available to commands explicitly)

## Requirements

Serpent requires Go 1.26 or newer. CI tests against the latest Go 1.26 patch release.

## Basic Usage

See `example/echo`:

```go
package main

import (
	"os"
	"strings"

	"github.com/coder/serpent"
)

func main() {
	var upper bool
	cmd := serpent.Command{
		Use:   "echo <text>",
		Short: "Prints the given text to the console.",
		Options: serpent.OptionSet{
			{
				Name:        "upper",
				Value:       serpent.BoolOf(&upper),
				Flag:        "upper",
				Description: "Prints the text in upper case.",
			},
		},
		Handler: func(inv *serpent.Invocation) error {
			if len(inv.Args) == 0 {
				inv.Stderr.Write([]byte("error: missing text\n"))
				os.Exit(1)
			}

			text := inv.Args[0]
			if upper {
				text = strings.ToUpper(text)
			}

			inv.Stdout.Write([]byte(text))
			return nil
		},
	}

	err := cmd.Invoke().WithOS().Run()
	if err != nil {
		panic(err)
	}
}
```

## Design
This Design section assumes you have a good understanding of how `cobra` works.

### Options

Serpent is designed for high-configurability. To us, that means providing
many ways to configure the same value (env, YAML, flags, etc.) and keeping
the code clean and testable as you scale the number of options.

Serpent's [Option](https://pkg.go.dev/github.com/coder/serpent#Option) type looks like:

```go
type Option struct {
	Name string
	Flag string
	Env string
	Default string
	Value pflag.Value
	// ...
}
```

And is used by each [Command](https://pkg.go.dev/github.com/coder/serpent#Command) when
passed as an array to the `Options` field.

Values are resolved in priority order: flag, environment variable, YAML config, then `Default`.

### Config files (YAML)

Options with a `YAML` key can be set from a config file. Add an option whose `Value` is a `*serpent.YAMLConfigPath`, and serpent will load that file before applying defaults:

```go
var configPath serpent.YAMLConfigPath
opts := serpent.OptionSet{
	{Name: "Config", Flag: "config", Env: "APP_CONFIG", Value: &configPath},
	{Name: "Port", Flag: "port", YAML: "port", Default: "8080", Value: serpent.Int64Of(&port)},
	{
		Name:  "Log Level",
		YAML:  "level",
		Group: &serpent.Group{Name: "Logging", YAML: "logging"},
		Value: serpent.EnumOf(&level, "debug", "info", "warn"),
	},
}
```

```yaml
port: 9090
logging:
  level: debug
```

`Group.YAML` keys nest options under mappings. Unknown keys are rejected.
JSON is valid YAML, so a `.json` config file works as well.
`OptionSet.MarshalYAML` produces a commented config populated with current values.

### JSON Schema

`OptionSet.JSONSchema` generates a JSON Schema (Draft 2020-12) describing the YAML config, for editor validation and CI linting:

```go
schema, err := opts.JSONSchema(serpent.JSONSchemaOptions{
	ID:          "https://example.com/schema/config.json",
	Title:       "Example Configuration",
	Description: "JSON schema for the example configuration file.",
	Comment:     "https://example.com",
})
```

`$schema` and a root `additionalProperties: false` are always emitted. `ID` (`$id`), `Title`, `Description` and `Comment` (`$comment`) are optional and are omitted when empty.
Set `Strict: true` to return an error instead of logging a warning when an option's type can't be described precisely.

Each option property also says how the option is set outside the config file. These `x-` keywords are annotations: validators ignore them and `LintJSONSchema` never counts them as constraints.

| Keyword | Emitted when | Value |
|---|---|---|
| `x-env` | `Option.Env` is set | The environment variable, e.g. `APP_PORT` |
| `x-flag` | `Option.Flag` is set | The long flag name without dashes, e.g. `port` |
| `deprecated` | `Option.UseInstead` is set | `true` |
| `x-use-instead` | `Option.UseInstead` names a replacement with a YAML key or a flag | Each replacement's YAML path (e.g. `server.address`), or `--<flag>` when it has no YAML key |

Two hooks let a caller apply its own policy and metadata:

```go
schema, err := opts.JSONSchema(serpent.JSONSchemaOptions{
	// Leave hidden options out of the schema. Nil includes every option.
	Include: func(opt serpent.Option) bool { return !opt.Hidden },
	// Called for each included option after the built-in keywords are set.
	Annotate: func(opt serpent.Option, path string, schema map[string]any) error {
		if opt.Annotations.IsSet("secret") {
			schema["x-secret"] = true
			schema["writeOnly"] = true
			delete(schema, "default")
		}
		return nil
	},
})
```

`Include` only sees options with a YAML key, and a group appears only if it holds an included option. `Annotate` receives the option's dotted YAML path and may add, change or delete any keyword; an error it returns stops generation. The schema is linted after `Annotate` runs, so `Strict` still catches a hook that removes a constraint.

Value types with a shared syntax are emitted once under the root `$defs` and referenced with `$ref`. Only the definitions a schema uses are emitted:

| `$defs` name | Go types | Schema |
|---|---|---|
| `duration` | `serpent.Duration` | Go/str2duration pattern (`1h30m`, `2d`, `500ms`), or the integer `0` |
| `goDuration` | `time.Duration` struct fields | `time.ParseDuration` pattern (no days or weeks) |
| `hostPort` | `serpent.HostPort` | `net.SplitHostPort` pattern |
| `url` | `serpent.URL` | `format: uri-reference`, nullable |
| `goRegexp` | `serpent.Regexp` | Go RE2 string, nullable |
| `uuid` | `serpent.UUID` | `format: uuid` and a canonical 8-4-4-4-12 pattern |
| `email` | `serpent.Email` | `format: email` |
| `ip` | `serpent.IP`, `netip.Addr`, `net.IP` | `format: ipv4` or `ipv6` |
| `cidr` | `serpent.CIDR`, `netip.Prefix` | IPv4/IPv6 prefix pattern |
| `hostname` | `serpent.Hostname` | `format: hostname` and an RFC 1123 pattern |
| `dateTime` | `time.Time` struct fields | `format: date-time` |

`format: duration` (ISO 8601, e.g. `PT1H`) and `format: regex` (ECMA-262) are deliberately not used, because they don't fully match Go syntax.

## Comparison with Cobra

Here is a comparison of the `help` output between a simple `echo` command in Cobra and Serpent.

### Cobra

```
echo is for echoing anything back. Echo works a lot like print, except it has a child command.

Usage:
  echo [string to echo] [flags]

Flags:
  -h, --help    help for echo
  -u, --upper   make the output uppercase
```

### Serpent

```
USAGE:
  echo <text>

  Prints the given text to the console.

OPTIONS:
      --upper bool
          Prints the text in upper case.
```

## Migrating from Cobra

Serpent is designed to be a replacement for Cobra and Viper. If you are familiar with Cobra, the transition to Serpent should be relatively straightforward. The main differences are:

*   **Command Structure:** Serpent uses a `serpent.Command` struct which is similar to `cobra.Command`.
*   **Options:** Serpent has a more flexible and powerful option system that allows you to define options from multiple sources (flags, environment variables, config files, etc.) in a single place.
*   **Middleware:** Serpent has a middleware system that allows you to compose functionality and apply it to your commands.
*   **Testability:** Serpent is designed to be more testable than Cobra. For example, OS stdout and stderr are only available to commands explicitly.

## Serpent vs. Cobra and Viper

Serpent is intended to be a complete replacement for both Cobra and Viper. While Viper is often used with Cobra to provide environment and config file support, Serpent has this functionality built-in. This results in a more integrated and streamlined experience.

## Examples

For a more comprehensive example of a large-scale CLI built with Serpent, please see the [coder/coder](https://github.com/coder/coder) repository.