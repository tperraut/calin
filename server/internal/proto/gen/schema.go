package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

type kind int

const (
	basicKind kind = iota
	structKind
	enumKind
	unionKind
	pointerKind
	sliceKind
	mapKind
	valueKind
)

type typeRef struct {
	kind kind
	name string
	elem *typeRef
}

type field struct {
	goName, jsonName string
	doc              []string
	typ              *typeRef
	omitted          bool
	required         bool
	defaultValue     string
	tsOptional       bool
	tsType           string
}

type enumValue struct {
	constant, wire string
}

type variant struct {
	wire  string
	typ   *wireType
	other bool
	// braces is for a variant whose TypeScript is `{}` with its tag, unlike one with the tag alone.
	braces  bool
	newtype bool
}

type wireType struct {
	kind   kind
	name   string
	doc    []string
	fields []field
	values []enumValue

	tag         string
	denyUnknown bool
	variants    []*variant

	union *wireType
	wire  string
}

type schema struct {
	types  []*wireType
	byName map[string]*wireType
}

// readSchema reads the wire types declared in the Go files of dir.
//
// A struct is a wire type when its fields have a json tag. `omitzero` and `omitempty` leave a nil,
// empty or false field out, and the field may be absent. Other tags:
//
//	wire:"default"       the field may be absent, and is then empty
//	wire:"default=x"     the same with the value x
//	wire:"required"      a pointer that must be present, null included
//	ts:"optional"        `name?: T` in TypeScript, implied by omitzero and omitempty
//	ts:"type=x"          the TypeScript type x
//
// A union is an interface with a directive, and so is each of its variants, in TypeScript order:
//
//	//wire:union tag=<tag> [deny-unknown]
//	//wire:union external
//	//wire:variant <Union> <wire name> [other|braces|newtype]
func readSchema(dir string) (*schema, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	s := &schema{byName: map[string]*wireType{}}
	fset := token.NewFileSet()
	var decls []*ast.GenDecl
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") || filepath.Base(path) == codecFile {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		for _, decl := range file.Decls {
			if decl, ok := decl.(*ast.GenDecl); ok {
				decls = append(decls, decl)
			}
		}
	}
	bodies := map[*wireType]*ast.StructType{}
	for _, decl := range decls {
		for _, spec := range decl.Specs {
			if spec, ok := spec.(*ast.TypeSpec); ok {
				if t, body := s.declare(spec, decl.Doc); t != nil && body != nil {
					bodies[t] = body
				}
			}
		}
	}
	for _, decl := range decls {
		if err := s.addVariant(decl); err != nil {
			return nil, err
		}
		if decl.Tok == token.CONST {
			s.addValues(decl)
		}
	}
	for t, body := range bodies {
		for _, f := range body.Fields.List {
			parsed, err := s.field(f)
			if err != nil {
				return nil, fmt.Errorf("%s: %s.%w", fset.Position(f.Pos()), t.name, err)
			}
			t.fields = append(t.fields, parsed)
		}
	}
	slices.SortFunc(s.types, func(a, b *wireType) int { return strings.Compare(a.name, b.name) })
	return s, nil
}

func (s *schema) declare(spec *ast.TypeSpec, doc *ast.CommentGroup) (*wireType, *ast.StructType) {
	t := &wireType{name: spec.Name.Name, doc: docLines(doc)}
	var body *ast.StructType
	switch typ := spec.Type.(type) {
	case *ast.StructType:
		_, isVariant := directive(doc, "wire:variant")
		if !isVariant && (len(typ.Fields.List) == 0 || typ.Fields.List[0].Tag == nil) {
			return nil, nil
		}
		t.kind, body = structKind, typ
	case *ast.InterfaceType:
		args, ok := directive(doc, "wire:union")
		if !ok {
			return nil, nil
		}
		t.kind = unionKind
		t.tag, _ = strings.CutPrefix(args[0], "tag=")
		if args[0] == "external" {
			t.tag = ""
		}
		t.denyUnknown = slices.Contains(args, "deny-unknown")
	case *ast.Ident:
		if typ.Name != "string" || !spec.Name.IsExported() {
			return nil, nil
		}
		t.kind = enumKind
	default:
		return nil, nil
	}
	s.types = append(s.types, t)
	s.byName[t.name] = t
	return t, body
}

func (s *schema) addVariant(decl *ast.GenDecl) error {
	args, ok := directive(decl.Doc, "wire:variant")
	if !ok {
		return nil
	}
	name := decl.Specs[0].(*ast.TypeSpec).Name.Name
	if len(args) < 2 || s.byName[args[0]] == nil || s.byName[args[0]].kind != unionKind {
		return fmt.Errorf("%s: want //wire:variant <union> <wire name>", name)
	}
	union, t := s.byName[args[0]], s.byName[name]
	t.union, t.wire = union, args[1]
	union.variants = append(union.variants, &variant{
		wire:    args[1],
		typ:     t,
		other:   slices.Contains(args, "other"),
		braces:  slices.Contains(args, "braces"),
		newtype: slices.Contains(args, "newtype"),
	})
	return nil
}

func (s *schema) addValues(decl *ast.GenDecl) {
	for _, spec := range decl.Specs {
		spec := spec.(*ast.ValueSpec)
		name, ok := spec.Type.(*ast.Ident)
		if !ok {
			continue
		}
		if t := s.byName[name.Name]; t != nil {
			wire, _ := strconv.Unquote(spec.Values[0].(*ast.BasicLit).Value)
			t.values = append(t.values, enumValue{spec.Names[0].Name, wire})
		}
	}
}

func (s *schema) field(f *ast.Field) (field, error) {
	parsed := field{goName: f.Names[0].Name, doc: docLines(f.Doc)}
	typ, err := s.ref(f.Type)
	if err != nil {
		return parsed, fmt.Errorf("%s: %w", parsed.goName, err)
	}
	parsed.typ = typ
	if f.Tag == nil {
		return parsed, nil
	}
	text, _ := strconv.Unquote(f.Tag.Value)
	tag := reflect.StructTag(text)
	name, omit, _ := strings.Cut(tag.Get("json"), ",")
	parsed.jsonName, parsed.omitted = name, omit != ""
	wire := tag.Get("wire")
	parsed.required = wire == "required" || (wire == "" && !parsed.omitted && typ.kind != pointerKind)
	_, parsed.defaultValue, _ = strings.Cut(wire, "default=")
	parsed.tsOptional = parsed.omitted
	for option := range strings.SplitSeq(tag.Get("ts"), ",") {
		if option == "optional" {
			parsed.tsOptional = true
		} else if tsType, ok := strings.CutPrefix(option, "type="); ok {
			parsed.tsType = tsType
		}
	}
	return parsed, nil
}

func (s *schema) ref(expr ast.Expr) (*typeRef, error) {
	inner := func(k kind, elem ast.Expr) (*typeRef, error) {
		ref, err := s.ref(elem)
		return &typeRef{kind: k, elem: ref}, err
	}
	switch expr := expr.(type) {
	case *ast.StarExpr:
		return inner(pointerKind, expr.X)
	case *ast.ArrayType:
		return inner(sliceKind, expr.Elt)
	case *ast.MapType:
		return inner(mapKind, expr.Value)
	case *ast.SelectorExpr:
		if expr.Sel.Name == "Value" {
			return &typeRef{kind: valueKind, name: "jsontext.Value"}, nil
		}
	case *ast.Ident:
		if t := s.byName[expr.Name]; t != nil {
			return &typeRef{kind: t.kind, name: t.name}, nil
		}
		if basicTypes[expr.Name] != "" {
			return &typeRef{kind: basicKind, name: expr.Name}, nil
		}
	}
	return nil, fmt.Errorf("a type without a wire form")
}

var basicTypes = map[string]string{
	"string": "string", "bool": "boolean", "float64": "number",
	"uint8": "number", "uint16": "number", "uint32": "number", "uint64": "number", "int32": "number", "int64": "number",
}

func directive(doc *ast.CommentGroup, name string) ([]string, bool) {
	if doc == nil {
		return nil, false
	}
	for _, line := range doc.List {
		if args, ok := strings.CutPrefix(line.Text, "//"+name+" "); ok {
			return strings.Fields(args), true
		}
	}
	return nil, false
}

func docLines(doc *ast.CommentGroup) []string {
	if doc == nil {
		return nil
	}
	var lines []string
	for _, line := range doc.List {
		text := strings.TrimPrefix(line.Text, "//")
		if text != "" && text[0] != ' ' {
			continue
		}
		lines = append(lines, text)
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
