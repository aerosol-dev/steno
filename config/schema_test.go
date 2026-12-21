package config

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

type schemaDoc struct {
	Schema               string                `json:"$schema"`
	Type                 string                `json:"type"`
	Ref                  string                `json:"$ref"`
	Properties           map[string]*schemaDoc `json:"properties"`
	Items                *schemaDoc            `json:"items"`
	AdditionalProperties json.RawMessage       `json:"additionalProperties"`
	Defs                 map[string]*schemaDoc `json:"$defs"`
}

func TestSchemaMatchesConfigStructs(t *testing.T) {
	raw, err := os.ReadFile("config.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var root schemaDoc
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatalf("parse schema: %v", err)
	}
	if root.Schema != "https://json-schema.org/draft/2020-12/schema" {
		t.Fatalf("schema dialect = %q", root.Schema)
	}
	usedDefs := map[string]bool{}
	if err := checkSchemaType(reflect.TypeOf(Config{}), &root, root.Defs, usedDefs); err != nil {
		t.Fatalf("config schema drift: %v", err)
	}
	for name := range root.Defs {
		if !usedDefs[name] {
			t.Errorf("schema $defs contains unused or unknown definition %q", name)
		}
	}
}

func checkSchemaType(goType reflect.Type, doc *schemaDoc, defs map[string]*schemaDoc, used map[string]bool) error {
	if doc == nil {
		return os.ErrInvalid
	}
	if doc.Ref != "" {
		const prefix = "#/$defs/"
		if !strings.HasPrefix(doc.Ref, prefix) {
			return os.ErrInvalid
		}
		name := strings.TrimPrefix(doc.Ref, prefix)
		target, ok := defs[name]
		if !ok {
			return os.ErrInvalid
		}
		used[name] = true
		return checkSchemaType(goType, target, defs, used)
	}
	switch goType.Kind() {
	case reflect.Struct:
		if doc.Type != "object" {
			return os.ErrInvalid
		}
		fields := map[string]reflect.Type{}
		for i := 0; i < goType.NumField(); i++ {
			f := goType.Field(i)
			tag := f.Tag.Get("json")
			if tag == "" || tag == "-" {
				continue
			}
			name := strings.Split(tag, ",")[0]
			fields[name] = f.Type
		}
		for name, fieldType := range fields {
			prop, ok := doc.Properties[name]
			if !ok {
				return os.ErrInvalid
			}
			if err := checkSchemaType(fieldType, prop, defs, used); err != nil {
				return err
			}
		}
		for name := range doc.Properties {
			if _, ok := fields[name]; !ok {
				return os.ErrInvalid
			}
		}
		return nil
	case reflect.Slice, reflect.Array:
		if doc.Type != "array" || doc.Items == nil {
			return os.ErrInvalid
		}
		return checkSchemaType(goType.Elem(), doc.Items, defs, used)
	case reflect.Map:
		if doc.Type != "object" || len(doc.AdditionalProperties) == 0 {
			return os.ErrInvalid
		}
		var elem schemaDoc
		if err := json.Unmarshal(doc.AdditionalProperties, &elem); err != nil {
			return os.ErrInvalid
		}
		return checkSchemaType(goType.Elem(), &elem, defs, used)
	default:
		want := ""
		switch goType.Kind() {
		case reflect.Bool:
			want = "boolean"
		case reflect.String:
			want = "string"
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			want = "integer"
		case reflect.Float32, reflect.Float64:
			want = "number"
		}
		if want == "" || doc.Type != want {
			return os.ErrInvalid
		}
		return nil
	}
}
