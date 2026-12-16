package serpent

import (
	"fmt"
	"slices"
	"strings"
)

// SchemaIssueKind identifies a schema lint finding. Empty objects are warnings;
// all other kinds are errors in strict mode.
type SchemaIssueKind int

const (
	SchemaIssueRequiredUnconstrained SchemaIssueKind = iota
	SchemaIssueUnconstrainedObject
	SchemaIssueUnconstrainedValue
	SchemaIssueUnconstrainedArray
	SchemaIssueEmptyObject
	SchemaIssueDanglingRef
)

func (k SchemaIssueKind) String() string {
	switch k {
	case SchemaIssueRequiredUnconstrained:
		return "required unconstrained"
	case SchemaIssueUnconstrainedObject:
		return "unconstrained object"
	case SchemaIssueUnconstrainedValue:
		return "unconstrained value"
	case SchemaIssueUnconstrainedArray:
		return "unconstrained array"
	case SchemaIssueEmptyObject:
		return "empty object"
	case SchemaIssueDanglingRef:
		return "dangling reference"
	default:
		return fmt.Sprintf("unknown schema issue (%d)", k)
	}
}

// SchemaIssue describes a finding at a JSON pointer. The root pointer is empty.
type SchemaIssue struct {
	Path string
	Kind SchemaIssueKind
}

func (k SchemaIssueKind) remedy() string {
	switch k {
	case SchemaIssueRequiredUnconstrained:
		return "a required value has no usable schema; declare its type and properties or additionalProperties"
	case SchemaIssueUnconstrainedObject:
		return "declare properties or a typed additionalProperties"
	case SchemaIssueUnconstrainedValue:
		return "declare a type"
	case SchemaIssueUnconstrainedArray:
		return "declare items so the element type is known; an empty array stays valid"
	case SchemaIssueEmptyObject:
		return "only {} is valid; add properties or remove the option"
	case SchemaIssueDanglingRef:
		return "the $ref names a $defs entry that does not exist at the schema root"
	default:
		return ""
	}
}

func (i SchemaIssue) Error() string {
	message := fmt.Sprintf("%s at %q", i.Kind, i.Path)
	if remedy := i.Kind.remedy(); remedy != "" {
		message += ": " + remedy
	}
	return message
}

const (
	schemaTypeObject = "object"
	schemaTypeArray  = "array"
)

// schemaAnnotationKeywords never constrain a value, so a schema made only of
// them (and x-* extension keywords) accepts anything.
var schemaAnnotationKeywords = []string{"title", "description", "default", "deprecated", "examples", "$comment", "readOnly", "writeOnly"}

// LintJSONSchema reports unconstrained values and objects in schema-valued
// keywords, and local "#/$defs/<name>" references with no matching root $defs
// entry. It does not otherwise resolve references or validate JSON Schema syntax.
// Required checks only matter for hand-written schemas: generated option
// schemas never emit required, because options may also be set by flag or env.
// Input maps must be acyclic and must not be mutated during the call.
func LintJSONSchema(schema map[string]any) []SchemaIssue {
	var issues []SchemaIssue
	defs, _ := schema[schemaKeyDefs].(map[string]any)
	var walk func(map[string]any, string)
	walk = func(s map[string]any, path string) {
		if kind, ok := schemaIssueKind(s); ok {
			issues = append(issues, SchemaIssue{Path: path, Kind: kind})
		}
		if ref, ok := s[schemaKeyRef].(string); ok && schemaRefDangling(ref, defs) {
			issues = append(issues, SchemaIssue{Path: path, Kind: SchemaIssueDanglingRef})
		}
		props, _ := s["properties"].(map[string]any)
		for _, name := range schemaStrings(s["required"]) {
			if property, ok := props[name].(map[string]any); ok {
				if _, unconstrained := schemaIssueKind(property); unconstrained {
					issues = append(issues, SchemaIssue{Path: schemaPointer(schemaPointer(path, "properties"), name), Kind: SchemaIssueRequiredUnconstrained})
				}
			}
		}
		for _, keyword := range []string{"properties", "$defs"} {
			children, _ := s[keyword].(map[string]any)
			for name, child := range children {
				if child, ok := child.(map[string]any); ok {
					walk(child, schemaPointer(schemaPointer(path, keyword), name))
				}
			}
		}
		for _, keyword := range []string{"additionalProperties", "items", "not"} {
			if child, ok := s[keyword].(map[string]any); ok {
				walk(child, schemaPointer(path, keyword))
			}
		}
		for _, keyword := range []string{"items", "prefixItems", "anyOf", "oneOf", "allOf"} {
			children, _ := s[keyword].([]any)
			for index, child := range children {
				if child, ok := child.(map[string]any); ok {
					walk(child, schemaPointer(schemaPointer(path, keyword), fmt.Sprint(index)))
				}
			}
		}
	}
	walk(schema, "")
	slices.SortFunc(issues, func(a, b SchemaIssue) int {
		aSeverity, bSeverity := a.Kind.severity(), b.Kind.severity()
		if aSeverity < bSeverity {
			return -1
		}
		if aSeverity > bSeverity {
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	return slices.Compact(issues)
}

func schemaRefDangling(ref string, defs map[string]any) bool {
	rest, local := strings.CutPrefix(ref, schemaDefsPointerPrefix)
	if !local {
		return false
	}
	name, _, _ := strings.Cut(rest, "/")
	name = strings.ReplaceAll(strings.ReplaceAll(name, "~1", "/"), "~0", "~")
	_, exists := defs[name]
	return !exists
}

func (k SchemaIssueKind) severity() SchemaIssueKind {
	if k == SchemaIssueUnconstrainedValue || k == SchemaIssueUnconstrainedArray || k == SchemaIssueDanglingRef {
		return SchemaIssueUnconstrainedObject
	}
	return k
}

func schemaIssueKind(s map[string]any) (SchemaIssueKind, bool) {
	if schemaAnnotationsOnly(s) {
		return SchemaIssueUnconstrainedValue, true
	}
	types := schemaStrings(s["type"])
	if slices.Contains(types, schemaTypeArray) {
		_, hasPrefix := s["prefixItems"]
		items, hasItems := s["items"]
		if !hasPrefix && (!hasItems || items == true) {
			return SchemaIssueUnconstrainedArray, true
		}
	}
	if !slices.Contains(types, schemaTypeObject) {
		return 0, false
	}
	properties, _ := s["properties"].(map[string]any)
	if len(properties) != 0 {
		return 0, false
	}
	additional, exists := s["additionalProperties"]
	if additional == false {
		return SchemaIssueEmptyObject, true
	}
	if !exists || additional == true {
		return SchemaIssueUnconstrainedObject, true
	}
	if additional, ok := additional.(map[string]any); ok && len(additional) == 0 {
		return SchemaIssueUnconstrainedObject, true
	}
	return 0, false
}

func schemaAnnotationsOnly(s map[string]any) bool {
	for keyword := range s {
		if !schemaAnnotationKeyword(keyword) {
			return false
		}
	}
	return true
}

// schemaAnnotationKeyword reports whether keyword is an annotation. Extension
// keywords (x-*) carry metadata for tools and never constrain a value.
func schemaAnnotationKeyword(keyword string) bool {
	return strings.HasPrefix(keyword, "x-") || slices.Contains(schemaAnnotationKeywords, keyword)
}

func schemaStrings(value any) []string {
	switch value := value.(type) {
	case string:
		return []string{value}
	case []string:
		return value
	case []any:
		var result []string
		for _, item := range value {
			if item, ok := item.(string); ok {
				result = append(result, item)
			}
		}
		return result
	default:
		return nil
	}
}

func schemaPointer(parent, token string) string {
	token = strings.ReplaceAll(token, "~", "~0")
	token = strings.ReplaceAll(token, "/", "~1")
	return parent + "/" + token
}
