package serpent_test

import (
	"encoding/json"
	"testing"

	"github.com/coder/serpent"
	"github.com/stretchr/testify/require"
)

func TestLintJSONSchema(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		schema map[string]any
		want   []serpent.SchemaIssue
	}{
		{name: "required rich parameters", schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"name": map[string]any{"type": "string"}, "rich_parameters": map[string]any{"type": "object", "description": "Workspace parameters"}},
			"required":   []string{"name", "rich_parameters"},
		}, want: []serpent.SchemaIssue{
			{Path: "/properties/rich_parameters", Kind: serpent.SchemaIssueRequiredUnconstrained},
			{Path: "/properties/rich_parameters", Kind: serpent.SchemaIssueUnconstrainedObject},
		}},
		{name: "fixed rich parameters", schema: map[string]any{
			"type": "object", "properties": map[string]any{"rich_parameters": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}}}, "required": []any{"rich_parameters"},
		}},
		{name: "nullable object", schema: map[string]any{"type": []string{"object", "null"}}, want: []serpent.SchemaIssue{{Kind: serpent.SchemaIssueUnconstrainedObject}}},
		{name: "decoded object", schema: map[string]any{"type": []any{"object"}, "additionalProperties": true}, want: []serpent.SchemaIssue{{Kind: serpent.SchemaIssueUnconstrainedObject}}},
		{name: "untyped map values", schema: map[string]any{"type": "object", "additionalProperties": map[string]any{}}, want: []serpent.SchemaIssue{
			{Kind: serpent.SchemaIssueUnconstrainedObject},
			{Path: "/additionalProperties", Kind: serpent.SchemaIssueUnconstrainedValue},
		}},
		{name: "empty object", schema: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}, want: []serpent.SchemaIssue{{Kind: serpent.SchemaIssueEmptyObject}}},
		{name: "empty object missing properties", schema: map[string]any{"type": "object", "additionalProperties": false}, want: []serpent.SchemaIssue{{Kind: serpent.SchemaIssueEmptyObject}}},
		{name: "required empty object", schema: map[string]any{"properties": map[string]any{"value": map[string]any{"type": "object", "additionalProperties": false}}, "required": []any{"value"}}, want: []serpent.SchemaIssue{
			{Path: "/properties/value", Kind: serpent.SchemaIssueRequiredUnconstrained},
			{Path: "/properties/value", Kind: serpent.SchemaIssueEmptyObject},
		}},
		{name: "required empty schema", schema: map[string]any{"properties": map[string]any{"a/b~c": map[string]any{}}, "required": []any{"a/b~c"}}, want: []serpent.SchemaIssue{
			{Path: "/properties/a~1b~0c", Kind: serpent.SchemaIssueRequiredUnconstrained},
			{Path: "/properties/a~1b~0c", Kind: serpent.SchemaIssueUnconstrainedValue},
		}},
		{name: "value keywords", schema: map[string]any{"type": "string", "default": map[string]any{}, "const": map[string]any{}, "enum": []any{map[string]any{}}, "examples": []any{map[string]any{}}}},
		{name: "root empty schema", schema: map[string]any{}, want: []serpent.SchemaIssue{{Kind: serpent.SchemaIssueUnconstrainedValue}}},
		{name: "required annotation only", schema: map[string]any{"properties": map[string]any{"p": map[string]any{"description": "x"}}, "required": []string{"p"}}, want: []serpent.SchemaIssue{
			{Path: "/properties/p", Kind: serpent.SchemaIssueRequiredUnconstrained},
			{Path: "/properties/p", Kind: serpent.SchemaIssueUnconstrainedValue},
		}},
		{name: "root annotation only", schema: map[string]any{"title": "t", "default": map[string]any{}}, want: []serpent.SchemaIssue{{Kind: serpent.SchemaIssueUnconstrainedValue}}},
		{name: "array without items", schema: map[string]any{"type": "array"}, want: []serpent.SchemaIssue{{Kind: serpent.SchemaIssueUnconstrainedArray}}},
		{name: "nullable array without items", schema: map[string]any{"type": []any{"array", "null"}}, want: []serpent.SchemaIssue{{Kind: serpent.SchemaIssueUnconstrainedArray}}},
		{name: "array items true", schema: map[string]any{"type": "array", "items": true}, want: []serpent.SchemaIssue{{Kind: serpent.SchemaIssueUnconstrainedArray}}},
		{name: "array with items and empty default", schema: map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "default": []any{}}},
		{name: "tuple array", schema: map[string]any{"type": "array", "prefixItems": []any{map[string]any{"type": "string"}}, "items": false}},
		{name: "required array without items", schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"tags": map[string]any{"type": "array", "description": "Tags"}},
			"required":   []any{"tags"},
		}, want: []serpent.SchemaIssue{
			{Path: "/properties/tags", Kind: serpent.SchemaIssueRequiredUnconstrained},
			{Path: "/properties/tags", Kind: serpent.SchemaIssueUnconstrainedArray},
		}},
		{name: "required array with items", schema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"tags": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}},
			"required":   []any{"tags"},
		}},
		{name: "array in anyOf", schema: map[string]any{"anyOf": []any{map[string]any{"type": "array"}, map[string]any{"type": "null"}}}, want: []serpent.SchemaIssue{{Path: "/anyOf/0", Kind: serpent.SchemaIssueUnconstrainedArray}}},
		{name: "typed with annotations", schema: map[string]any{"type": "string", "description": "x"}},
		{name: "typed with extension keywords", schema: map[string]any{"type": "string", "x-env": "APP_TOKEN", "x-secret": true, "writeOnly": true}},
		{name: "extension keywords only", schema: map[string]any{"title": "t", "x-env": "APP_VALUE", "x-flag": "value", "x-use-instead": []any{"other"}, "writeOnly": true}, want: []serpent.SchemaIssue{{Kind: serpent.SchemaIssueUnconstrainedValue}}},
		{name: "enum with annotations", schema: map[string]any{"enum": []any{"a", "b"}, "description": "x"}},
		{name: "resolved ref", schema: map[string]any{
			"$defs":      map[string]any{"duration": map[string]any{"type": "string"}},
			"properties": map[string]any{"timeout": map[string]any{"$ref": "#/$defs/duration", "title": "Timeout"}},
		}},
		{name: "dangling ref", schema: map[string]any{
			"properties": map[string]any{"timeout": map[string]any{"$ref": "#/$defs/duration"}},
		}, want: []serpent.SchemaIssue{{Path: "/properties/timeout", Kind: serpent.SchemaIssueDanglingRef}}},
		{name: "nested dangling ref", schema: map[string]any{
			"$defs": map[string]any{"a/b": map[string]any{"type": "string"}},
			"items": map[string]any{"anyOf": []any{map[string]any{"$ref": "#/$defs/a~1b"}, map[string]any{"$ref": "#/$defs/missing/properties/x"}}},
		}, want: []serpent.SchemaIssue{{Path: "/items/anyOf/1", Kind: serpent.SchemaIssueDanglingRef}}},
		{name: "remote ref ignored", schema: map[string]any{"$ref": "https://example.com/schema.json"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			before, err := json.Marshal(tc.schema)
			require.NoError(t, err)
			for range 3 {
				require.Equal(t, tc.want, serpent.LintJSONSchema(tc.schema))
			}
			after, err := json.Marshal(tc.schema)
			require.NoError(t, err)
			require.Equal(t, before, after)
			var decoded map[string]any
			require.NoError(t, json.Unmarshal(before, &decoded))
			require.Equal(t, tc.want, serpent.LintJSONSchema(decoded))
		})
	}
}

func TestLintJSONSchema_Traversal(t *testing.T) {
	t.Parallel()
	for _, keyword := range []string{"properties", "$defs", "additionalProperties", "items", "not", "prefixItems", "anyOf", "oneOf", "allOf"} {
		t.Run(keyword, func(t *testing.T) {
			t.Parallel()
			child := map[string]any{}
			schema := map[string]any{}
			path := "/" + keyword
			switch keyword {
			case "properties", "$defs":
				schema[keyword] = map[string]any{"child": child}
				path += "/child"
			case "prefixItems", "anyOf", "oneOf", "allOf":
				schema[keyword] = []any{child}
				path += "/0"
			default:
				schema[keyword] = child
			}
			require.Equal(t, []serpent.SchemaIssue{{Path: path, Kind: serpent.SchemaIssueUnconstrainedValue}}, serpent.LintJSONSchema(schema))
		})
	}
	t.Run("items list", func(t *testing.T) {
		t.Parallel()
		schema := map[string]any{"type": "array", "items": []any{map[string]any{"type": "string"}, map[string]any{}}}
		require.Equal(t, []serpent.SchemaIssue{{Path: "/items/1", Kind: serpent.SchemaIssueUnconstrainedValue}}, serpent.LintJSONSchema(schema))
	})
}

func TestLintJSONSchema_Order(t *testing.T) {
	t.Parallel()
	schema := map[string]any{"properties": map[string]any{
		"z": map[string]any{}, "a": map[string]any{},
		"object": map[string]any{"type": "object"},
		"empty":  map[string]any{"type": "object", "additionalProperties": false},
	}, "required": []string{"z", "a"}}
	require.Equal(t, []serpent.SchemaIssue{
		{Path: "/properties/a", Kind: serpent.SchemaIssueRequiredUnconstrained},
		{Path: "/properties/z", Kind: serpent.SchemaIssueRequiredUnconstrained},
		{Path: "/properties/a", Kind: serpent.SchemaIssueUnconstrainedValue},
		{Path: "/properties/object", Kind: serpent.SchemaIssueUnconstrainedObject},
		{Path: "/properties/z", Kind: serpent.SchemaIssueUnconstrainedValue},
		{Path: "/properties/empty", Kind: serpent.SchemaIssueEmptyObject},
	}, serpent.LintJSONSchema(schema))
}

func TestSchemaIssue_Error(t *testing.T) {
	t.Parallel()
	issue := serpent.SchemaIssue{Path: "/properties/parameters", Kind: serpent.SchemaIssueRequiredUnconstrained}
	require.Equal(t, `required unconstrained at "/properties/parameters": a required value has no usable schema; declare its type and properties or additionalProperties`, issue.Error())
	require.Equal(t, `unknown schema issue (99) at ""`, serpent.SchemaIssue{Kind: 99}.Error())
	require.Equal(t, "unknown schema issue (99)", serpent.SchemaIssueKind(99).String())
}
