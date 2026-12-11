package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// P22 A8, derived instead of listed: every value the provider decodes an API answer into is found in its own source
// (each client Get, Do and DoQuery call whose operation is a client.Op* and whose out argument has a static type), and
// each JSON field of that type must exist in a success answer (200, 201, 202) the OpenAPI document gives that
// operation, nested objects and arrays included. A field the API renames therefore fails here, for every resource and
// data source, without anyone adding the struct to a list. Type-checked with the standard library only (go/types and
// the compiler's export data, which `go test` has built), so it runs offline.
func TestEveryDecodedAnswerMatchesItsOperationsSchema(t *testing.T) {
	b, err := os.ReadFile("../../../apps/control/openapi/v1.json")
	if errors.Is(err, os.ErrNotExist) {
		t.Skip("not in the Unrent monorepo (the published provider repository has no OpenAPI document)")
	}
	if err != nil {
		t.Fatal(err)
	}
	doc, err := parseContractDoc(b)
	if err != nil {
		t.Fatal(err)
	}
	calls, err := decodedCalls(".")
	if err != nil {
		t.Fatal(err)
	}
	// The derivation must keep finding the calls: a refactor that hides them (e.g. behind a helper taking `any`)
	// would otherwise turn this test into a no-op.
	if len(calls) < 250 {
		t.Fatalf("found only %d typed client calls in the provider's source; the derivation no longer sees them", len(calls))
	}
	ops := map[string]bool{}
	used := map[string]bool{}
	var problems []string
	for _, c := range calls {
		ops[c.op] = true
		schemas, ok := doc.success[c.op]
		if !ok {
			problems = append(problems, c.pos+": "+c.op+" is not an operation of the API")
			continue
		}
		if len(schemas) == 0 {
			problems = append(problems, c.pos+": "+c.op+" decodes its answer into "+c.typ.String()+", but the API documents no JSON answer")
			continue
		}
		for _, m := range doc.missing(c.typ, schemas) {
			if _, ok := undocumentedButRead[c.op+" "+m]; ok {
				used[c.op+" "+m] = true
				continue
			}
			problems = append(problems, c.pos+": "+c.op+" reads "+m+", which the API's answer does not have")
		}
	}
	for k := range undocumentedButRead {
		if !used[k] {
			problems = append(problems, "undocumentedButRead names "+k+", which is no longer read or is now documented: remove it")
		}
	}
	sort.Strings(problems)
	for _, p := range problems {
		t.Error(p)
	}
	t.Logf("%d typed client calls over %d operations checked against the OpenAPI document", len(calls), len(ops))
}

// The exceptions, each with why it is not drift. Keep this list short: an entry that is no longer needed fails the test.
var undocumentedButRead = map[string]string{
	// memberRequestAcceptedAPI is shared with updateMember, whose 200 answer carries the member; these operations
	// answer MemberRequestAccepted only, so member stays nil and is never used for them.
	"OpCreateMemberGrant member":    "shared struct",
	"OpCreateInvitation member":     "shared struct",
	"OpSetMemberRestriction member": "shared struct",
	"OpRemoveMember member":         "shared struct",
}

// The check itself: it catches a renamed field, nested and in a list.
func TestContractCheckFindsARenamedField(t *testing.T) {
	doc, err := parseContractDoc([]byte(`{"components":{"schemas":{
		"Thing":{"type":"object","properties":{"id":{"type":"string"},"items":{"type":"array","items":{"$ref":"#/components/schemas/Item"}}}},
		"Item":{"type":"object","properties":{"name":{"type":"string"}}}}},
		"paths":{"/things":{"get":{"operationId":"getThing","responses":{"200":{"content":{"application/json":{"schema":{"$ref":"#/components/schemas/Thing"}}}}}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	pkg := types.NewPackage("x", "x")
	str := types.Typ[types.String]
	item := types.NewStruct([]*types.Var{types.NewField(token.NoPos, pkg, "Nmae", str, false)}, []string{`json:"nmae"`})
	thing := types.NewStruct([]*types.Var{
		types.NewField(token.NoPos, pkg, "ID", str, false),
		types.NewField(token.NoPos, pkg, "Items", types.NewSlice(item), false),
	}, []string{`json:"id"`, `json:"items,omitempty"`})
	got := doc.missing(thing, doc.success["OpGetThing"])
	if !reflect.DeepEqual(got, []string{"items.nmae"}) {
		t.Fatalf("missing = %v, want [items.nmae]", got)
	}
}

type contractSchema struct {
	Ref                  string                     `json:"$ref"`
	Properties           map[string]*contractSchema `json:"properties"`
	AdditionalProperties json.RawMessage            `json:"additionalProperties"`
	Items                *contractSchema            `json:"items"`
	OneOf                []*contractSchema          `json:"oneOf"`
	AnyOf                []*contractSchema          `json:"anyOf"`
	AllOf                []*contractSchema          `json:"allOf"`
}

type contractDoc struct {
	schemas map[string]*contractSchema
	success map[string][]*contractSchema // "OpName" → the JSON schemas of its 2xx answers
}

func parseContractDoc(b []byte) (*contractDoc, error) {
	var raw struct {
		Components struct {
			Schemas map[string]*contractSchema `json:"schemas"`
		} `json:"components"`
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	d := &contractDoc{schemas: raw.Components.Schemas, success: map[string][]*contractSchema{}}
	for _, methods := range raw.Paths {
		for _, m := range methods {
			var op struct {
				OperationID string `json:"operationId"`
				Responses   map[string]struct {
					Content map[string]struct {
						Schema *contractSchema `json:"schema"`
					} `json:"content"`
				} `json:"responses"`
			}
			if json.Unmarshal(m, &op) != nil || op.OperationID == "" {
				continue // parameters and other path-level keys
			}
			name := "Op" + strings.ToUpper(op.OperationID[:1]) + op.OperationID[1:]
			list := []*contractSchema{}
			for _, code := range []string{"200", "201", "202"} {
				if s := op.Responses[code].Content["application/json"].Schema; s != nil {
					list = append(list, s)
				}
			}
			d.success[name] = list
		}
	}
	return d, nil
}

// alternatives resolves references and flattens oneOf/anyOf/allOf into the concrete schemas a value may have.
func (d *contractDoc) alternatives(list []*contractSchema) []*contractSchema {
	var out []*contractSchema
	var walk func(s *contractSchema, depth int)
	walk = func(s *contractSchema, depth int) {
		if s == nil || depth > 32 {
			return
		}
		if s.Ref != "" {
			walk(d.schemas[strings.TrimPrefix(s.Ref, "#/components/schemas/")], depth+1)
			return
		}
		if len(s.OneOf)+len(s.AnyOf)+len(s.AllOf) > 0 {
			for _, x := range append(append(append([]*contractSchema{}, s.OneOf...), s.AnyOf...), s.AllOf...) {
				walk(x, depth+1)
			}
			if s.Properties == nil && s.Items == nil {
				return
			}
		}
		out = append(out, s)
	}
	for _, s := range list {
		walk(s, 0)
	}
	return out
}

// missing lists the JSON fields of typ (dotted paths) that none of the schemas has. A schema that leaves an object
// open (no properties, or additionalProperties), and Go types that are not structs (maps, any, json.RawMessage,
// scalars), are not checked further.
func (d *contractDoc) missing(typ types.Type, schemas []*contractSchema) []string {
	var out []string
	seen := map[string]bool{}
	var check func(where string, typ types.Type, schemas []*contractSchema, depth int)
	check = func(where string, typ types.Type, schemas []*contractSchema, depth int) {
		if depth > 16 {
			return
		}
		alts := d.alternatives(schemas)
		for {
			switch u := typ.Underlying().(type) {
			case *types.Pointer:
				typ = u.Elem()
				continue
			case *types.Slice, *types.Array:
				var items []*contractSchema
				for _, s := range alts {
					if s.Items != nil {
						items = append(items, s.Items)
					}
				}
				if len(items) == 0 {
					return // the schema does not say what the list holds
				}
				if sl, ok := u.(*types.Slice); ok {
					typ = sl.Elem()
				} else {
					typ = u.(*types.Array).Elem()
				}
				alts = d.alternatives(items)
				continue
			}
			break
		}
		st, ok := typ.Underlying().(*types.Struct)
		if !ok {
			return
		}
		props := map[string][]*contractSchema{}
		for _, s := range alts {
			if s.Properties == nil {
				return // an object the schema leaves open
			}
			for k, v := range s.Properties {
				props[k] = append(props[k], v)
			}
		}
		if len(alts) == 0 {
			return
		}
		for i := 0; i < st.NumFields(); i++ {
			f := st.Field(i)
			tag := reflect.StructTag(st.Tag(i)).Get("json")
			name, _, _ := strings.Cut(tag, ",")
			if name == "-" {
				continue
			}
			if f.Embedded() && name == "" {
				check(where, f.Type(), schemas, depth+1) // its fields are this object's
				continue
			}
			if name == "" || !f.Exported() {
				continue
			}
			path := name
			if where != "" {
				path = where + "." + name
			}
			p, ok := props[name]
			if !ok {
				if !seen[path] {
					seen[path] = true
					out = append(out, path)
				}
				continue
			}
			check(path, f.Type(), p, depth+1)
		}
	}
	check("", typ, schemas, 0)
	sort.Strings(out)
	return out
}

type decodedCall struct {
	pos string
	op  string
	typ types.Type
}

// decodedCalls type-checks the provider package (its non-test files) and returns every client call that decodes an
// answer: (*client.Client).Get(ctx, op, p, q, out), Do(ctx, op, p, body, out) and DoQuery(ctx, op, p, q, body, out),
// where op is a client.Op* variable and out is &v or a pointer of a concrete type.
func decodedCalls(dir string) ([]decodedCall, error) {
	fset := token.NewFileSet()
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, n := range names {
		if strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, n, nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		// Platform-specific files (badge_parent_*.go) need the build context; the contract does not live there.
		if !buildsHere(f) {
			continue
		}
		files = append(files, f)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}}
	var firstErr error
	exports, err := exportData(dir)
	if err != nil {
		return nil, err
	}
	lookup := func(path string) (io.ReadCloser, error) {
		file, ok := exports[path]
		if !ok || file == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(file)
	}
	conf := types.Config{Importer: importer.ForCompiler(fset, "gc", lookup), Error: func(e error) {
		if firstErr == nil {
			firstErr = e
		}
	}}
	if _, err := conf.Check("unrent.dev/terraform-provider-unrent/internal/provider", fset, files, info); err != nil && len(info.Types) == 0 {
		return nil, err
	}
	if firstErr != nil {
		return nil, firstErr
	}
	var out []decodedCall
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			outArg := map[string]int{"Get": 4, "Do": 4, "DoQuery": 5}[sel.Sel.Name]
			if outArg == 0 || len(call.Args) != outArg+1 {
				return true
			}
			fn, ok := info.Uses[sel.Sel].(*types.Func)
			if !ok || fn.Pkg() == nil || !strings.HasSuffix(fn.Pkg().Path(), "/internal/client") {
				return true
			}
			opSel, ok := call.Args[1].(*ast.SelectorExpr)
			if !ok || !strings.HasPrefix(opSel.Sel.Name, "Op") {
				return true
			}
			if v, ok := info.Uses[opSel.Sel].(*types.Var); !ok || v.Pkg() == nil || !strings.HasSuffix(v.Pkg().Path(), "/internal/client") {
				return true
			}
			tv, ok := info.Types[call.Args[outArg]]
			if !ok || tv.IsNil() {
				return true
			}
			ptr, ok := tv.Type.(*types.Pointer)
			if !ok {
				return true // an interface value passed through a helper: its callers' types are not known here
			}
			p := fset.Position(call.Pos())
			out = append(out, decodedCall{pos: filepath.Base(p.Filename) + ":" + strconv.Itoa(p.Line), op: opSel.Sel.Name, typ: ptr.Elem()})
			return true
		})
	}
	return out, nil
}

// exportData asks the go command for the compiled export data of the package's dependencies (built, or taken from the
// build cache: no network once the module cache has them, which `go test` needed anyway).
func exportData(dir string) (map[string]string, error) {
	cmd := exec.Command("go", "list", "-export", "-deps", "-f", "{{.ImportPath}}\t{{.Export}}", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=linux")
	b, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, fmt.Errorf("go list -export: %v: %s", err, ee.Stderr)
		}
		return nil, err
	}
	out := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		path, file, _ := strings.Cut(line, "\t")
		out[path] = file
	}
	return out, nil
}

// buildsHere: a file without a //go:build line, or one whose constraint names linux (CI and the release run there).
func buildsHere(f *ast.File) bool {
	for _, g := range f.Comments {
		if g.Pos() > f.Package {
			break
		}
		for _, c := range g.List {
			if strings.HasPrefix(c.Text, "//go:build ") {
				expr := strings.TrimPrefix(c.Text, "//go:build ")
				return strings.Contains(expr, "linux") && !strings.Contains(expr, "!linux")
			}
		}
	}
	return true
}
