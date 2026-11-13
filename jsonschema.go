package serpent

import (
	"encoding"
	"encoding/json"
	"fmt"
	"log"
	"reflect"
	"slices"
	"strings"

	"github.com/spf13/pflag"
	"gopkg.in/yaml.v3"
)

const (
	jsonSchemaDraft       = "https://json-schema.org/draft/2020-12/schema"
	durationSchemaPattern = `^(?:0|(?:[0-9]+(?:\.[0-9]+)?w)?(?:[0-9]+(?:\.[0-9]+)?d)?(?:[0-9]+(?:\.[0-9]+)?h)?(?:[0-9]+(?:\.[0-9]+)?m)?(?:[0-9]+(?:\.[0-9]+)?s)?(?:[0-9]+(?:\.[0-9]+)?ms)?(?:[0-9]+(?:\.[0-9]+)?(?:us|µs))?(?:[0-9]+(?:\.[0-9]+)?ns)?)$`
	hostPortSchemaPattern = `^(?:\[[^\[\]]*\]|[^:\[\]]*):[^:\[\]]*$`
)

// JSONSchema describes YAML configuration using JSON Schema Draft 2020-12.
// Unconstrained loosely defined types produce a warning and a weaker schema. Validators
// and dynamic defaults are not executed, and option values are never modified.
func (optSet OptionSet) JSONSchema() (map[string]any, error) {
	root := schemaObject()
	root["$schema"] = jsonSchemaDraft
	groups := map[string]map[string]any{}
	occupied := map[string]bool{}
	for _, opt := range optSet {
		if opt.YAML == "" {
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
		schema, fresh := schemaValue(value, path)
		schemaMetadata(schema, opt.Name, opt.Description)
		if len(opt.UseInstead) > 0 {
			schema["deprecated"] = true
		}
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
		parent["properties"].(map[string]any)[opt.YAML] = schema
	}
	return root, nil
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

func schemaValue(v pflag.Value, path string) (map[string]any, pflag.Value) {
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
		s["type"] = "string"
		s["minLength"] = 1
		s["pattern"] = durationSchemaPattern
		fresh = new(Duration)
	case *HostPort:
		s["type"] = "string"
		s["pattern"] = hostPortSchemaPattern
		fresh = new(HostPort)
	case *URL:
		s["type"] = []string{"string", "null"}
		s["format"] = "uri-reference"
		fresh = new(URL)
	case *Regexp:
		s["type"] = []string{"string", "null"}
		s["format"] = "regex"
		fresh = new(Regexp)
	case interface{ schemaType() reflect.Type }:
		s = schemaReflect(v.schemaType(), path, map[reflect.Type]bool{})
		fresh = reflect.New(reflect.TypeOf(v).Elem()).Interface().(pflag.Value)
	default:
		schemaWarning(path, reflect.TypeOf(v))
	}
	return s, fresh
}

func (s *Struct[T]) schemaType() reflect.Type { return reflect.TypeFor[T]() }

func schemaWarning(path string, typ reflect.Type) {
	log.Printf("serpent: JSON Schema for %q: unsupported or recursive type %v; update the option type to describe it; allowing any value", path, typ)
}

func schemaNullable(s map[string]any) map[string]any {
	if typ, ok := s["type"].(string); ok {
		s["type"] = []string{typ, "null"}
	}
	return s
}

func schemaReflect(t reflect.Type, path string, active map[reflect.Type]bool) map[string]any {
	if active[t] {
		schemaWarning(path, t)
		return map[string]any{}
	}
	active[t] = true
	defer delete(active, t)
	if t.Kind() == reflect.Pointer {
		return schemaNullable(schemaReflect(t.Elem(), path, active))
	}
	textType := reflect.TypeFor[encoding.TextMarshaler]()
	if t.Implements(textType) || reflect.PointerTo(t).Implements(textType) {
		return map[string]any{"type": "string"}
	}
	yamlType := reflect.TypeFor[yaml.Marshaler]()
	if t.Implements(yamlType) || reflect.PointerTo(t).Implements(yamlType) {
		schemaWarning(path, t)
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
		s := map[string]any{"type": "array", "items": schemaReflect(t.Elem(), path+"[]", active)}
		if t.Kind() == reflect.Slice {
			return schemaNullable(s)
		}
		s["minItems"], s["maxItems"] = t.Len(), t.Len()
		return s
	case reflect.Map:
		if t.Key().Kind() != reflect.String {
			break
		}
		return schemaNullable(map[string]any{"type": "object", "additionalProperties": schemaReflect(t.Elem(), path+".*", active)})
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
			fieldSchema := schemaReflect(f.Type, path+"."+name, active)
			if slices.Contains(tag[1:], "inline") {
				if fields, ok := fieldSchema["properties"].(map[string]any); ok {
					for k, v := range fields {
						if _, exists := props[k]; exists {
							schemaWarning(path, t)
							return map[string]any{}
						}
						props[k] = v
					}
				} else if additional, ok := fieldSchema["additionalProperties"]; ok {
					s["additionalProperties"] = additional
				} else {
					schemaWarning(path, t)
					return map[string]any{}
				}
				continue
			}
			if _, exists := props[name]; exists {
				schemaWarning(path, t)
				return map[string]any{}
			}
			props[name] = fieldSchema
		}
		return s
	}
	schemaWarning(path, t)
	return map[string]any{}
}
