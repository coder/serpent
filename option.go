package serpent

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"

	"github.com/hashicorp/go-multierror"
	"github.com/spf13/pflag"
	"golang.org/x/xerrors"
)

type ValueSource string

const (
	ValueSourceNone    ValueSource = ""
	ValueSourceFlag    ValueSource = "flag"
	ValueSourceEnv     ValueSource = "env"
	ValueSourceYAML    ValueSource = "yaml"
	ValueSourceDefault ValueSource = "default"
)

var valueSourcePriority = []ValueSource{
	ValueSourceFlag,
	ValueSourceEnv,
	ValueSourceYAML,
	ValueSourceDefault,
	ValueSourceNone,
}

// Option is a configuration option for a CLI application.
type Option struct {
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	// Required means this value must be set by some means. It requires
	// `ValueSource != ValueSourceNone`
	// If `Default` is set, then `Required` is ignored.
	Required bool `json:"required,omitempty"`

	// Flag is the long name of the flag used to configure this option. If unset,
	// flag configuring is disabled.
	Flag string `json:"flag,omitempty"`
	// FlagShorthand is the one-character shorthand for the flag. If unset, no
	// shorthand is used.
	FlagShorthand string `json:"flag_shorthand,omitempty"`

	// Env is the environment variable used to configure this option. If unset,
	// environment configuring is disabled.
	Env string `json:"env,omitempty"`

	// YAML is the YAML key used to configure this option. If unset, YAML
	// configuring is disabled.
	YAML string `json:"yaml,omitempty"`

	// Default is parsed into Value if set.
	// Must be `""` if `DefaultFn` != nil
	Default string `json:"default,omitempty"`
	// DefaultFn is called to compute the default value dynamically.
	// It is evaluated during SetDefaults(), after env/flag/yaml parsing,
	// but BEFORE static Default values are applied. This means if your
	// DefaultFn depends on another option, that option must get its value
	// from env, flag, or yaml - not from a static Default or DefaultFn.
	//
	// The result populates the Default field (for JSON marshalling) and
	// is applied to Value if no higher-priority source set it.
	DefaultFn func() string `json:"-"`
	// Value includes the types listed in values.go.
	Value pflag.Value `json:"value,omitempty"`

	// Annotations enable extensions to serpent higher up in the stack. It's useful for
	// help formatting and documentation generation.
	Annotations Annotations `json:"annotations,omitempty"`

	// Group is a group hierarchy that helps organize this option in help, configs
	// and other documentation.
	Group *Group `json:"group,omitempty"`

	// UseInstead is a list of options that should be used instead of this one.
	// The field is used to generate a deprecation warning.
	UseInstead []Option `json:"use_instead,omitempty"`

	Hidden bool `json:"hidden,omitempty"`

	ValueSource ValueSource `json:"value_source,omitempty"`

	CompletionHandler CompletionHandlerFunc `json:"-"`
}

// validatable is implemented by values that check their contents after
// being decoded without Set, e.g. Validator.
type validatable interface {
	runValidate() error
}

// optionNoMethods is just a wrapper around Option so we can defer to the
// default json.Unmarshaler behavior.
type optionNoMethods Option

func (o *Option) UnmarshalJSON(data []byte) error {
	// If an option has no values, we have no idea how to unmarshal it.
	// So just discard the json data.
	if o.Value == nil {
		o.Value = &DiscardValue
	}

	return json.Unmarshal(data, (*optionNoMethods)(o))
}

func (o Option) YAMLPath() string {
	if o.YAML == "" {
		return ""
	}
	var gs []string
	for _, g := range o.Group.Ancestry() {
		gs = append(gs, g.YAML)
	}
	return strings.Join(append(gs, o.YAML), ".")
}

// OptionSet is a group of options that can be applied to a command.
type OptionSet []Option

type decodedJSONOption struct {
	optionNoMethods
	Value json.RawMessage `json:"value"`
}

// UnmarshalJSON applies each entry to the existing option with the same name.
// A missing or null value preserves that binding and its source. For wrapped
// values that can be staged, the serialized zero with no source also counts
// as unset. Unknown options keep their metadata and discard their value.
// Custom values and Struct payloads decode in place and may change on error.
func (optSet *OptionSet) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	t, err := dec.Token()
	if err != nil {
		return xerrors.Errorf("read array open bracket: %w", err)
	}
	if t != json.Delim('[') {
		return xerrors.Errorf("expected array open bracket, got %q", t)
	}

	for i := 0; dec.More(); i++ {
		var entry decodedJSONOption
		if err := dec.Decode(&entry); err != nil {
			return xerrors.Errorf("decode %d option: %w", i, err)
		}
		index := slices.IndexFunc(*optSet, func(opt Option) bool { return opt.Name == entry.Name })
		if index < 0 {
			option := Option(entry.optionNoMethods)
			option.Value = DiscardValue
			*optSet = append(*optSet, option)
			continue
		}
		option, commit, err := prepareJSONOption((*optSet)[index], entry)
		if err != nil {
			return err
		}
		if commit != nil {
			commit()
		}
		(*optSet)[index] = option
	}

	if _, err := dec.Token(); err != nil {
		return xerrors.Errorf("read array close bracket: %w", err)
	}
	return nil
}

func prepareJSONOption(current Option, entry decodedJSONOption) (Option, func(), error) {
	next := Option(entry.optionNoMethods)
	next.Value = current.Value
	if len(entry.Value) == 0 || bytes.Equal(entry.Value, []byte("null")) {
		next.ValueSource = current.ValueSource
		return next, nil, nil
	}

	stage, staged := stageOptionValue(current.Value)
	value := current.Value
	if staged {
		value = stage.value
	}
	_, validates := value.(validatable)
	if staged && validates && next.ValueSource == ValueSourceNone && isUnsetJSONValue(entry.Value, stage.zero) {
		next.ValueSource = current.ValueSource
		return next, nil, nil
	}
	if err := json.Unmarshal(entry.Value, &value); err != nil {
		return Option{}, nil, xerrors.Errorf("decode option %q value: %w", current.Name, err)
	}
	if validator, ok := value.(validatable); ok && (staged || next.ValueSource != ValueSourceNone) {
		if err := validator.runValidate(); err != nil {
			return Option{}, nil, xerrors.Errorf("validate option %q value: %w", current.Name, err)
		}
	}
	if staged {
		return next, stage.commit, nil
	}
	next.Value = value
	return next, nil, nil
}

func isUnsetJSONValue(raw json.RawMessage, zero pflag.Value) bool {
	encoded, err := json.Marshal(zero)
	if err != nil {
		return false
	}
	var compact bytes.Buffer
	return json.Compact(&compact, raw) == nil && bytes.Equal(compact.Bytes(), encoded)
}

// Add adds the given Options to the OptionSet.
func (optSet *OptionSet) Add(opts ...Option) {
	*optSet = append(*optSet, opts...)
}

// Filter will only return options that match the given filter. (return true)
func (optSet OptionSet) Filter(filter func(opt Option) bool) OptionSet {
	cpy := make(OptionSet, 0)
	for _, opt := range optSet {
		if filter(opt) {
			cpy = append(cpy, opt)
		}
	}
	return cpy
}

// FlagSet returns a pflag.FlagSet for the OptionSet.
func (optSet *OptionSet) FlagSet() *pflag.FlagSet {
	if optSet == nil {
		return &pflag.FlagSet{}
	}

	fs := pflag.NewFlagSet("", pflag.ContinueOnError)
	for _, opt := range *optSet {
		if opt.Flag == "" {
			continue
		}
		var noOptDefValue string
		{
			no, ok := opt.Value.(NoOptDefValuer)
			if ok {
				noOptDefValue = no.NoOptDefValue()
			}
		}

		val := opt.Value
		if val == nil {
			val = DiscardValue
		}

		fs.AddFlag(&pflag.Flag{
			Name:        opt.Flag,
			Shorthand:   opt.FlagShorthand,
			Usage:       opt.Description,
			Value:       val,
			DefValue:    "",
			Changed:     false,
			Deprecated:  "",
			NoOptDefVal: noOptDefValue,
			Hidden:      opt.Hidden,
		})
	}
	fs.Usage = func() {
		_, _ = os.Stderr.WriteString("Override (*FlagSet).Usage() to print help text.\n")
	}
	return fs
}

// ParseEnv parses the given environment variables into the OptionSet.
// Use EnvsWithPrefix to filter out prefixes.
func (optSet *OptionSet) ParseEnv(vs []EnvVar) error {
	if optSet == nil {
		return nil
	}

	var merr *multierror.Error

	// We parse environment variables first instead of using a nested loop to
	// avoid N*M complexity when there are a lot of options and environment
	// variables.
	envs := make(map[string]string)
	for _, v := range vs {
		envs[v.Name] = v.Value
	}

	for i, opt := range *optSet {
		if opt.Env == "" {
			continue
		}

		envVal, ok := envs[opt.Env]
		if !ok {
			// Homebrew strips all environment variables that do not start with `HOMEBREW_`.
			// This prevented using brew to invoke the Coder agent, because the environment
			// variables to not get passed down.
			//
			// A customer wanted to use their custom tap inside a workspace, which was failing
			// because the agent lacked the environment variables to authenticate with Git.
			envVal, ok = envs[`HOMEBREW_`+opt.Env]
		}
		if !ok {
			continue
		}

		(*optSet)[i].ValueSource = ValueSourceEnv
		if err := opt.Value.Set(envVal); err != nil {
			merr = multierror.Append(
				merr, xerrors.Errorf("parse %q: %w", opt.Name, err),
			)
		}
	}

	return merr.ErrorOrNil()
}

// SetDefaults sets the default values for each Option, skipping values
// that already have a value source.
func (optSet *OptionSet) SetDefaults() error {
	if optSet == nil {
		return nil
	}

	var merr *multierror.Error

	// All default values are queued up and applied at the same time.
	// This ensures a deterministic output regardless of the order of the options.
	//
	// If the value is assigned immediately, the outcome of 1 DefaultFn can
	// affect the outcome of another DefaultFn, which can lead to non-deterministic
	// behavior depending on the order of the options.
	queuedDefaultValues := make(map[int]string)
	for i, opt := range *optSet {
		// Use DefaultFn to set the 'Default' field.
		if opt.DefaultFn != nil {
			if opt.Default != "" {
				merr = multierror.Append(
					merr,
					xerrors.Errorf(
						"option %q: cannot set both Default and DefaultFn",
						opt.Name,
					),
				)
				continue
			}
			queuedDefaultValues[i] = opt.DefaultFn()
		}
	}

	for i, v := range queuedDefaultValues {
		(*optSet)[i].Default = v
	}

	// It's common to have multiple options with the same value to
	// handle deprecation. We group the options by value so that we
	// don't let other options overwrite user input.
	groupByValue := make(map[pflag.Value][]*Option)
	for i := range *optSet {
		opt := &(*optSet)[i]
		if opt.Value == nil {
			merr = multierror.Append(
				merr,
				xerrors.Errorf(
					"parse %q: no Value field set\nFull opt: %+v",
					opt.Name, opt,
				),
			)
			continue
		}

		groupByValue[opt.Value] = append(groupByValue[opt.Value], opt)
	}

	// Sorts by value source, then a default value being set.
	sortOptionByValueSourcePriorityOrDefault := func(a, b *Option) int {
		if a.ValueSource != b.ValueSource {
			return slices.Index(valueSourcePriority, a.ValueSource) - slices.Index(valueSourcePriority, b.ValueSource)
		}
		if a.Default != b.Default {
			if a.Default == "" {
				return 1
			}
			if b.Default == "" {
				return -1
			}
		}
		return 0
	}
	for _, opts := range groupByValue {
		// Sort the options by priority and whether or not a default is
		// set. This won't affect the value but represents correctness
		// from whence the value originated.
		slices.SortFunc(opts, sortOptionByValueSourcePriorityOrDefault)

		// If the first option has a value source, then we don't need to
		// set the default, but mark the source for all options.
		if opts[0].ValueSource != ValueSourceNone {
			for _, opt := range opts[1:] {
				opt.ValueSource = opts[0].ValueSource
			}
			continue
		}

		var optWithDefault *Option
		for _, opt := range opts {
			if opt.Default == "" {
				continue
			}
			if optWithDefault != nil && optWithDefault.Default != opt.Default {
				merr = multierror.Append(
					merr,
					xerrors.Errorf(
						"parse %q: multiple defaults set for the same value: %q and %q (%q)",
						opt.Name, opt.Default, optWithDefault.Default, optWithDefault.Name,
					),
				)
				continue
			}
			optWithDefault = opt
		}
		if optWithDefault == nil {
			continue
		}
		if err := optWithDefault.Value.Set(optWithDefault.Default); err != nil {
			merr = multierror.Append(
				merr, xerrors.Errorf("parse %q: %w", optWithDefault.Name, err),
			)
		}
		for _, opt := range opts {
			opt.ValueSource = ValueSourceDefault
		}
	}

	return merr.ErrorOrNil()
}

// ByName returns the Option with the given name, or nil if no such option
// exists.
func (optSet OptionSet) ByName(name string) *Option {
	for i := range optSet {
		if optSet[i].Name == name {
			return &optSet[i]
		}
	}
	return nil
}

func (optSet OptionSet) ByFlag(flag string) *Option {
	if flag == "" {
		return nil
	}
	for i := range optSet {
		opt := &optSet[i]
		if opt.Flag == flag {
			return opt
		}
	}
	return nil
}
