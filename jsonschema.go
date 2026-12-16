package serpent

import (
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"reflect"
	"slices"
	"strings"

	"github.com/spf13/pflag"
	"gopkg.in/yaml.v3"
)

const (
	jsonSchemaDraft  = "https://json-schema.org/draft/2020-12/schema"
	schemaKeySchema  = "$schema"
	schemaKeyID      = "$id"
	schemaKeyComment = "$comment"
)

// JSONSchemaOptions configures OptionSet.JSONSchema. Optional; by default it produces a
// schema with only the generated root keywords ($schema, type, properties and additionalProperties).
type JSONSchemaOptions struct {
	// Strict rejects unsupported types and unconstrained schemas.
	// Empty objects are logged as warnings and do not cause an error.
	Strict bool
	// Id displays as $id in schema, is where the schema can be downloaded from.
	ID string
	// Title is the human consumable friendly display name of the schema.
	Title string
	// Description is an optional field to supply for the schema.
	Description string
	// Comment displays as "$comment" in schema, is an optional field to supply.
	Comment string
	// Include filter function whether an option with a YAML key appears in the schema.
	Include func(opt Option) bool
	// Annotate is called for each included option after the built-in keywords are set.
	// It may add, change or delete keywords in schema.
	Annotate func(opt Option, path string, schema map[string]any) error
}

const (
	// SchemaKeywordEnv names the environment variable that sets an option.
	SchemaKeywordEnv = "x-env"
	// SchemaKeywordFlag names the long flag (without dashes) that sets an option.
	SchemaKeywordFlag = "x-flag"
	// SchemaKeywordUseInstead lists the replacements of a deprecated option
	SchemaKeywordUseInstead = "x-use-instead"
)

// JSONSchema describes YAML configuration using JSON Schema Draft 2020-12.
// Unconstrained loosely defined types produce a warning and a weaker schema unless Strict is set.
func (optSet OptionSet) JSONSchema(o JSONSchemaOptions) (map[string]any, error) {
	builder := new(schemaBuilder)
	root := schemaObject()
	root[schemaKeySchema] = jsonSchemaDraft
	if o.ID != "" {
		root[schemaKeyID] = o.ID
	}
	if o.Comment != "" {
		root[schemaKeyComment] = o.Comment
	}
	schemaMetadata(root, o.Title, o.Description)
	groups := map[string]map[string]any{}
	occupied := map[string]bool{}
	for _, opt := range optSet {
		if opt.YAML == "" || (o.Include != nil && !o.Include(opt)) {
			continue
		}
		var ancestry []*Group
		seen := map[*Group]bool{}
		for g := opt.Group; g != nil; g = g.Parent {
			if seen[g] {
				return nil, fmt.Errorf("option %q: cyclic group ancestry", opt.Name)
			}
			seen[g] = true
			if g.YAML == "" {
				return nil, fmt.Errorf("option %q: group YAML name is empty", opt.Name)
			}
			ancestry = append(ancestry, g)
		}
		slices.Reverse(ancestry)
		parent := root
		var keys []string
		for _, g := range ancestry {
			keys = append(keys, g.YAML)
			path := strings.Join(keys, ".")
			if occupied[path] {
				return nil, fmt.Errorf("option/group collision at %q", path)
			}
			child := groups[path]
			if child == nil {
				child = schemaObject()
				schemaMetadata(child, g.Name, g.Description)
				parent["properties"].(map[string]any)[g.YAML] = child
				groups[path] = child
			}
			parent = child
		}
		path := strings.Join(append(keys, opt.YAML), ".")
		if occupied[path] || groups[path] != nil {
			return nil, fmt.Errorf("duplicate option or group path %q", path)
		}
		occupied[path] = true
		value, err := schemaUnwrap(opt.Value)
		if err != nil {
			return nil, fmt.Errorf("option %q: %w", path, err)
		}
		schema, fresh := builder.schemaValue(value, path)
		schemaMetadata(schema, opt.Name, opt.Description)
		schemaOptionKeywords(schema, opt)
		if opt.Default != "" && fresh != nil {
			if err := fresh.Set(opt.Default); err != nil {
				return nil, fmt.Errorf("default for %q: %w", path, err)
			}
			doc, err := yaml.Marshal(fresh)
			if err != nil {
				return nil, fmt.Errorf("default for %q: %w", path, err)
			}
			var decoded any
			if err := yaml.Unmarshal(doc, &decoded); err != nil {
				return nil, fmt.Errorf("default for %q: %w", path, err)
			}
			encoded, err := json.Marshal(decoded)
			if err != nil {
				return nil, fmt.Errorf("default for %q: %w", path, err)
			}
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				return nil, fmt.Errorf("default for %q: %w", path, err)
			}
			schema["default"] = decoded
		}
		if o.Annotate != nil {
			if err := o.Annotate(opt, path, schema); err != nil {
				return nil, fmt.Errorf("annotate %q: %w", path, err)
			}
		}
		parent["properties"].(map[string]any)[opt.YAML] = schema
	}
	if len(builder.uses) > 0 {
		root[schemaKeyDefs] = builder.defs()
	}
	var failures []error
	for _, warning := range builder.warnings {
		if o.Strict {
			failures = append(failures, warning)
		} else {
			log.Print(warning)
		}
	}
	for _, issue := range LintJSONSchema(root) {
		if o.Strict && issue.Kind != SchemaIssueEmptyObject {
			failures = append(failures, issue)
		} else {
			log.Printf("serpent: JSON Schema: %v", issue)
		}
	}
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	return root, nil
}

type schemaBuilder struct {
	warnings []error
	uses     map[string]bool
}

func schemaObject() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
}

func schemaMetadata(s map[string]any, title, description string) {
	if title != "" {
		s["title"] = title
	}
	if description != "" {
		s["description"] = description
	}
}

// schemaOptionKeywords adds the deprecation and x- keywords that describe how
// an option is set outside the config file.
func schemaOptionKeywords(s map[string]any, opt Option) {
	if opt.Env != "" {
		s[SchemaKeywordEnv] = opt.Env
	}
	if opt.Flag != "" {
		s[SchemaKeywordFlag] = opt.Flag
	}
	if len(opt.UseInstead) == 0 {
		return
	}
	s["deprecated"] = true
	var replacements []string
	for _, replacement := range opt.UseInstead {
		if path := replacement.YAMLPath(); path != "" {
			replacements = append(replacements, path)
		} else if replacement.Flag != "" {
			replacements = append(replacements, "--"+replacement.Flag)
		}
	}
	if len(replacements) > 0 {
		s[SchemaKeywordUseInstead] = replacements
	}
}

func schemaUnwrap(v pflag.Value) (pflag.Value, error) {
	seen := map[any]bool{}
	for {
		if v == nil || (reflect.ValueOf(v).Kind() == reflect.Pointer && reflect.ValueOf(v).IsNil()) {
			return nil, fmt.Errorf("nil option value")
		}
		if reflect.TypeOf(v).Comparable() {
			if seen[v] {
				return nil, fmt.Errorf("cyclic value wrapper")
			}
			seen[v] = true
		} else if _, ok := v.(interface{ Underlying() pflag.Value }); ok {
			return nil, fmt.Errorf("non-comparable value wrapper %T", v)
		}
		wrapper, ok := v.(interface{ Underlying() pflag.Value })
		if !ok {
			return v, nil
		}
		v = wrapper.Underlying()
	}
}

func (b *schemaBuilder) schemaValue(v pflag.Value, path string) (map[string]any, pflag.Value) {
	s := map[string]any{}
	var fresh pflag.Value
	switch v := v.(type) {
	case *Int64:
		s["type"] = "integer"
		fresh = new(Int64)
	case *Float64:
		s["type"] = "number"
		fresh = new(Float64)
	case *Bool:
		s["type"] = "boolean"
		fresh = new(Bool)
	case *String:
		s["type"] = []string{"string", "null"}
		fresh = new(String)
	case *YAMLConfigPath:
		s["type"] = "string"
		fresh = new(YAMLConfigPath)
	case *StringArray:
		s["type"] = []string{"array", "null"}
		s["items"] = map[string]any{"type": "string"}
		fresh = new(StringArray)
	case *Enum:
		s["type"] = "string"
		s["enum"] = append([]string{}, v.Choices...)
		fresh = EnumOf(new(string), v.Choices...)
	case *EnumArray:
		s["type"] = "array"
		s["items"] = map[string]any{"type": "string", "enum": append([]string{}, v.Choices...)}
		fresh = EnumArrayOf(new([]string), v.Choices...)
	case *Duration:
		s = b.ref(schemaDefDuration)
		fresh = new(Duration)
	case *HostPort:
		s = b.ref(schemaDefHostPort)
		fresh = new(HostPort)
	case *URL:
		s = b.ref(schemaDefURL)
		fresh = new(URL)
	case *Regexp:
		s = b.ref(schemaDefRegexp)
		fresh = new(Regexp)
	case *UUID:
		s = b.ref(schemaDefUUID)
		fresh = new(UUID)
	case *Email:
		s = b.ref(schemaDefEmail)
		fresh = new(Email)
	case *IP:
		s = b.ref(schemaDefIP)
		fresh = new(IP)
	case *CIDR:
		s = b.ref(schemaDefCIDR)
		fresh = new(CIDR)
	case *Hostname:
		s = b.ref(schemaDefHostname)
		fresh = new(Hostname)
	case interface{ schemaType() reflect.Type }:
		s = b.schemaReflect(v.schemaType(), path, map[reflect.Type]bool{})
		fresh = reflect.New(reflect.TypeOf(v).Elem()).Interface().(pflag.Value)
	default:
		b.schemaWarning(path, reflect.TypeOf(v))
	}
	return s, fresh
}

func (s *Struct[T]) schemaType() reflect.Type { return reflect.TypeFor[T]() }

func (b *schemaBuilder) schemaWarning(path string, typ reflect.Type) {
	b.warnings = append(b.warnings, fmt.Errorf("serpent: JSON Schema for %q: unsupported or recursive type %v; update the option type to describe it; allowing any value", path, typ))
}

func schemaNullable(s map[string]any) map[string]any {
	if _, ok := s[schemaKeyRef]; ok {
		return map[string]any{"anyOf": []any{s, map[string]any{"type": "null"}}}
	}
	if typ, ok := s["type"].(string); ok {
		s["type"] = []string{typ, "null"}
	}
	return s
}

func (b *schemaBuilder) schemaReflect(t reflect.Type, path string, active map[reflect.Type]bool) map[string]any {
	if active[t] {
		b.schemaWarning(path, t)
		return map[string]any{}
	}
	active[t] = true
	defer delete(active, t)
	if t.Kind() == reflect.Pointer {
		return schemaNullable(b.schemaReflect(t.Elem(), path, active))
	}
	if name, ok := schemaDefTypes[t]; ok {
		return b.ref(name)
	}
	textType := reflect.TypeFor[encoding.TextMarshaler]()
	if t.Implements(textType) || reflect.PointerTo(t).Implements(textType) {
		return map[string]any{"type": "string"}
	}
	yamlType := reflect.TypeFor[yaml.Marshaler]()
	if t.Implements(yamlType) || reflect.PointerTo(t).Implements(yamlType) {
		b.schemaWarning(path, t)
		return map[string]any{}
	}
	switch t.Kind() {
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		s := map[string]any{"type": "array", "items": b.schemaReflect(t.Elem(), path+"[]", active)}
		if t.Kind() == reflect.Slice {
			return schemaNullable(s)
		}
		s["minItems"], s["maxItems"] = t.Len(), t.Len()
		return s
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			break
		}
		return schemaNullable(map[string]any{"type": "object", "additionalProperties": b.schemaReflect(t.Elem(), path+".*", active)})
	case reflect.Struct:
		s := schemaObject()
		props := s["properties"].(map[string]any)
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			tag := strings.Split(f.Tag.Get("yaml"), ",")
			if tag[0] == "-" {
				continue
			}
			name := tag[0]
			if name == "" {
				name = strings.ToLower(f.Name)
			}
			fieldSchema := b.schemaReflect(f.Type, path+"."+name, active)
			if slices.Contains(tag[1:], "inline") {
				if fields, ok := fieldSchema["properties"].(map[string]any); ok {
					for k, v := range fields {
						if _, exists := props[k]; exists {
							b.schemaWarning(path, t)
							return map[string]any{}
						}
						props[k] = v
					}
				} else if additional, ok := fieldSchema["additionalProperties"]; ok {
					s["additionalProperties"] = additional
				} else {
					b.schemaWarning(path, t)
					return map[string]any{}
				}
				continue
			}
			if _, exists := props[name]; exists {
				b.schemaWarning(path, t)
				return map[string]any{}
			}
			props[name] = fieldSchema
		}
		return s
	}
	b.schemaWarning(path, t)
	return map[string]any{}
}
