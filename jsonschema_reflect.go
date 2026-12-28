package serpent

import (
	"encoding"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/spf13/pflag"
	"gopkg.in/yaml.v3"
)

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
	typ := reflect.TypeOf(v)
	if typ.Kind() == reflect.Pointer {
		if name, ok := schemaDefTypes[typ.Elem()]; ok {
			return b.ref(name), reflect.New(typ.Elem()).Interface().(pflag.Value)
		}
	}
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
	case interface{ schemaType() reflect.Type }:
		s = b.schemaReflect(v.schemaType(), path, map[reflect.Type]bool{})
		fresh = reflect.New(typ.Elem()).Interface().(pflag.Value)
	default:
		b.schemaWarning(path, typ)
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
	s = maps.Clone(s)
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
		return b.schemaStruct(t, path, active)
	}
	b.schemaWarning(path, t)
	return map[string]any{}
}

func (b *schemaBuilder) schemaStruct(t reflect.Type, path string, active map[reflect.Type]bool) map[string]any {
	object := schemaObject()
	for i := range t.NumField() {
		field := t.Field(i)
		name, inline := schemaFieldInfo(field)
		if name == "" {
			continue
		}
		child := b.schemaReflect(field.Type, path+"."+name, active)
		var ok bool
		if inline {
			ok = schemaMergeInline(object, child)
		} else {
			ok = schemaAddProperty(object, name, child)
		}
		if !ok {
			b.schemaWarning(path, t)
			return map[string]any{}
		}
	}
	return object
}

// Mirror yaml.v3 field naming and exclusion. An empty name skips the field.
func schemaFieldInfo(field reflect.StructField) (name string, inline bool) {
	if !field.IsExported() {
		return "", false
	}
	tag := strings.Split(field.Tag.Get("yaml"), ",")
	name = tag[0]
	if name == "-" {
		return "", false
	}
	if name == "" {
		name = strings.ToLower(field.Name)
	}
	return name, slices.Contains(tag[1:], "inline")
}

func schemaAddProperty(object map[string]any, name string, value any) bool {
	props := object["properties"].(map[string]any)
	if _, exists := props[name]; exists {
		return false
	}
	props[name] = value
	return true
}

// The caller discards the entire object if an inline field conflicts.
func schemaMergeInline(object, child map[string]any) bool {
	if fields, ok := child["properties"].(map[string]any); ok {
		for name, value := range fields {
			if !schemaAddProperty(object, name, value) {
				return false
			}
		}
		return true
	}
	additional, ok := child["additionalProperties"]
	if ok {
		object["additionalProperties"] = additional
	}
	return ok
}
