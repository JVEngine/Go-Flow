package flow

import (
	"fmt"
	"go/types"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	gfInt = 1 << iota
	gfFloat
	gfText
	gfBool
	gfVoid
	gfIntList
	gfFloatList
	gfTextList
	gfBoolList
	gfRecord
	gfScalar  = gfInt | gfFloat | gfText | gfBool
	gfList    = gfIntList | gfFloatList | gfTextList | gfBoolList
	gfValue   = gfScalar | gfList | gfRecord
	gfNumeric = gfInt | gfFloat
)

func gfListType(scalar int) int {
	switch scalar {
	case gfInt:
		return gfIntList
	case gfFloat:
		return gfFloatList
	case gfText:
		return gfTextList
	case gfBool:
		return gfBoolList
	default:
		return 0
	}
}

type gfType struct {
	mask   int
	line   int
	record *gfRecordDef
}
type gfRecordDef struct {
	name, goName string
	fields       map[string]gfRecordField
	ordered      []gfRecordField
}
type gfGoPackage struct {
	alias, goName, path string
	pkg                 *types.Package
}
type gfGoFunction struct {
	pkg    *gfGoPackage
	name   string
	params []int
	result int
}
type gfBinding struct {
	name, goName string
	typ          *gfType
	mutable      bool
}
type gfFunction struct {
	name, goName string
	params       []*gfBinding
	result       *gfType
	body         []*gfStmt
	requires     []*gfExpr
	ensures      []*gfExpr
	scope        *gfScope
	returns      bool
	host         bool
	exported     bool
	module       bool
}
type gfScope struct {
	names    map[string]*gfBinding
	bindings []*gfBinding
}
type gfConstraint struct {
	types   []*gfType
	allowed [][]int
	line    int
}
type gfPendingField struct {
	receiver *gfType
	expr     *gfExpr
}
type gfChecker struct {
	types           []*gfType
	constraints     []gfConstraint
	fields          []gfPendingField
	functions       map[string]*gfFunction
	records         map[string]*gfRecordDef
	recordOrder     []*gfRecordDef
	goPackages      map[string]*gfGoPackage
	moduleFunctions map[string]string
	moduleRecords   map[string]string
	moduleAliases   map[string]bool
	ordered         []*gfFunction
	program         []*gfStmt
	main            *gfScope
	next            int
}

func (c *gfChecker) newType(mask, line int) *gfType {
	t := &gfType{mask: mask, line: line}
	c.types = append(c.types, t)
	return t
}
func (c *gfChecker) constraint(line int, ts []*gfType, allowed ...[]int) {
	c.constraints = append(c.constraints, gfConstraint{types: ts, allowed: allowed, line: line})
}
func (c *gfChecker) equal(a, b *gfType, line int) {
	if a.record != nil && b.record != nil && a.record != b.record {
		// Preserve conflicting nominal types for the solver to reject.
	} else if a.record != nil && b.mask&gfRecord != 0 {
		b.mask, b.record = gfRecord, a.record
	}
	if b.record != nil && a.record != nil && a.record != b.record {
		// Preserve conflicting nominal types for the solver to reject.
	} else if b.record != nil && a.mask&gfRecord != 0 {
		a.mask, a.record = gfRecord, b.record
	}
	c.constraint(line, []*gfType{a, b}, []int{gfInt, gfInt}, []int{gfFloat, gfFloat},
		[]int{gfText, gfText}, []int{gfBool, gfBool}, []int{gfVoid, gfVoid},
		[]int{gfIntList, gfIntList}, []int{gfFloatList, gfFloatList},
		[]int{gfTextList, gfTextList}, []int{gfBoolList, gfBoolList}, []int{gfRecord, gfRecord})
}
func (c *gfChecker) restrict(t *gfType, mask, line int) {
	c.equal(t, c.newType(mask, line), line)
}
func gfError(line int, message string, args ...any) error {
	return fmt.Errorf("line %d: %s", line, fmt.Sprintf(message, args...))
}
func (c *gfChecker) declare(scope *gfScope, name string, mutable bool, line int) (*gfBinding, error) {
	if scope.names[name] != nil || c.functions[name] != nil || c.records[name] != nil || c.goPackages[name] != nil {
		return nil, gfError(line, "duplicate name %q", name)
	}
	b := &gfBinding{name: name, goName: fmt.Sprintf("gfV%d", c.next), typ: c.newType(gfValue, line), mutable: mutable}
	c.next++
	scope.names[name] = b
	scope.bindings = append(scope.bindings, b)
	return b, nil
}
func gfNewScope() *gfScope { return &gfScope{names: map[string]*gfBinding{}} }
func firstRune(value string) rune {
	r, _ := utf8.DecodeRuneInString(value)
	return r
}
func gfGoFieldName(name string) string {
	r, size := utf8.DecodeRuneInString(name)
	return string(unicode.ToUpper(r)) + name[size:]
}
func gfHasReturn(body []*gfStmt) bool {
	for _, s := range body {
		if s.kind == "return" || gfHasReturn(s.body) || gfHasReturn(s.other) {
			return true
		}
	}
	return false
}
func gfCheck(body []*gfStmt, goPackages map[string]*gfGoPackage, moduleFunctions, moduleRecords map[string]string) (*gfChecker, error) {
	c := &gfChecker{functions: map[string]*gfFunction{}, records: map[string]*gfRecordDef{}, goPackages: goPackages,
		moduleFunctions: moduleFunctions, moduleRecords: moduleRecords, moduleAliases: map[string]bool{},
		program: body, main: gfNewScope()}
	for qualified := range moduleFunctions {
		alias, _, _ := strings.Cut(qualified, ".")
		c.moduleAliases[alias] = true
	}
	for qualified := range moduleRecords {
		alias, _, _ := strings.Cut(qualified, ".")
		c.moduleAliases[alias] = true
	}
	for _, s := range body {
		if s.kind != "record" {
			continue
		}
		if c.records[s.name] != nil {
			return nil, gfError(s.line, "duplicate record %q", s.name)
		}
		if !unicode.IsUpper(firstRune(s.name)) {
			return nil, gfError(s.line, "record type names must begin with an uppercase letter")
		}
		record := &gfRecordDef{name: s.name, goName: s.name, fields: map[string]gfRecordField{}}
		goFields := map[string]string{}
		for _, field := range s.fields {
			field.goName = gfGoFieldName(field.name)
			if earlier, exists := goFields[field.goName]; exists {
				return nil, gfError(field.line, "record fields %q and %q map to the same Go field", earlier, field.name)
			}
			goFields[field.goName] = field.name
			record.fields[field.name] = field
			record.ordered = append(record.ordered, field)
		}
		c.records[s.name] = record
		c.recordOrder = append(c.recordOrder, record)
	}
	for i, s := range body {
		if s.kind == "flow" {
			if i != 0 || s.name == "" {
				return nil, gfError(s.line, "flow header must appear once, before statements, with a nonempty name")
			}
		}
		if s.kind != "define" && s.kind != "host" {
			continue
		}
		if c.records[s.name] != nil {
			return nil, gfError(s.line, "function name %q conflicts with a record", s.name)
		}
		if c.goPackages[s.name] != nil {
			return nil, gfError(s.line, "function name %q conflicts with an import alias", s.name)
		}
		if c.functions[s.name] != nil {
			return nil, gfError(s.line, "duplicate function %q", s.name)
		}
		f := &gfFunction{name: s.name, goName: fmt.Sprintf("gfF%d", len(c.ordered)), body: s.body, scope: gfNewScope(), returns: s.kind == "host" || gfHasReturn(s.body), host: s.kind == "host", exported: s.exported && s.moduleID == "", module: s.moduleID != ""}
		mask := gfValue
		var resultRecord *gfRecordDef
		if !f.returns {
			mask = gfVoid
		}
		if s.resultTypeName != "" {
			recordName := s.resultTypeName
			if imported := c.moduleRecords[recordName]; imported != "" {
				recordName = imported
			}
			record := c.records[recordName]
			if record == nil {
				return nil, gfError(s.line, "unknown record type %q", recordName)
			}
			mask = gfRecord
			resultRecord = record
		} else if s.resultType != 0 {
			mask = s.resultType
		}
		f.result = c.newType(mask, s.line)
		f.result.record = resultRecord
		c.functions[s.name] = f
		c.ordered = append(c.ordered, f)
		s.function = f
	}
	// Allocate parameters after all function names are known.
	for _, s := range body {
		if s.kind != "define" && s.kind != "host" {
			continue
		}
		for i, name := range s.params {
			b, err := c.declare(s.function.scope, name, true, s.line)
			if err != nil {
				return nil, err
			}
			if len(s.paramTypes) > 0 {
				b.typ.mask = s.paramTypes[i]
				if s.paramTypeNames[i] != "" {
					recordName := s.paramTypeNames[i]
					if imported := c.moduleRecords[recordName]; imported != "" {
						recordName = imported
					}
					record := c.records[recordName]
					if record == nil {
						return nil, gfError(s.line, "unknown record type %q", recordName)
					}
					b.typ.record = record
				}
			}
			s.function.params = append(s.function.params, b)
		}
	}
	for _, f := range c.ordered {
		if f.host {
			continue
		}
		if err := c.contracts(f); err != nil {
			return nil, err
		}
	}
	for _, f := range c.ordered {
		if f.host {
			continue
		}
		init := map[*gfBinding]bool{}
		for _, b := range f.params {
			init[b] = true
		}
		_, exits, err := c.statements(f.body, f.scope, init, f, 0, false)
		if err != nil {
			return nil, err
		}
		if (f.returns || f.exported) && !exits {
			return nil, gfError(f.result.line, "function %q must return a value on every path", f.name)
		}
	}
	if _, _, err := c.statements(body, c.main, map[*gfBinding]bool{}, nil, 0, true); err != nil {
		return nil, err
	}
	if err := c.solve(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *gfChecker) contracts(fn *gfFunction) error {
	ensureSeen := false
	for len(fn.body) > 0 && (fn.body[0].kind == "requires" || fn.body[0].kind == "ensures") {
		clause := fn.body[0]
		fn.body = fn.body[1:]
		if clause.kind == "requires" && ensureSeen {
			return gfError(clause.line, "requires clauses must precede ensures clauses")
		}
		if clause.kind == "ensures" {
			ensureSeen = true
			fn.ensures = append(fn.ensures, clause.exprs[0])
		} else {
			fn.requires = append(fn.requires, clause.exprs[0])
		}
	}
	init := map[*gfBinding]bool{}
	for _, parameter := range fn.params {
		init[parameter] = true
	}
	for _, condition := range fn.requires {
		if err := c.expression(condition, fn.scope, init); err != nil {
			return err
		}
		if err := gfCheckContractPurity(condition); err != nil {
			return err
		}
		c.restrict(condition.typ, gfBool, condition.line)
	}
	if len(fn.ensures) == 0 {
		return nil
	}
	if !fn.returns {
		return gfError(fn.result.line, "ensures clauses require a function that returns a value")
	}
	if fn.scope.names["result"] != nil {
		return gfError(fn.result.line, "parameter \"result\" conflicts with the ensures result binding")
	}
	result := &gfBinding{name: "result", goName: "gfContractResult", typ: fn.result}
	ensureScope := gfNewScope()
	for name, binding := range fn.scope.names {
		ensureScope.names[name] = binding
	}
	ensureScope.names["result"] = result
	init[result] = true
	for _, condition := range fn.ensures {
		if err := c.expression(condition, ensureScope, init); err != nil {
			return err
		}
		if err := gfCheckContractPurity(condition); err != nil {
			return err
		}
		c.restrict(condition.typ, gfBool, condition.line)
	}
	return nil
}

func gfCheckContractPurity(expression *gfExpr) error {
	if expression.op == "call" || expression.op == "goCall" {
		return gfError(expression.line, "function calls are not allowed in contracts")
	}
	for _, argument := range expression.args {
		if err := gfCheckContractPurity(argument); err != nil {
			return err
		}
	}
	return nil
}

func gfCopyInit(in map[*gfBinding]bool) map[*gfBinding]bool {
	out := map[*gfBinding]bool{}
	for b, v := range in {
		out[b] = v
	}
	return out
}
func (c *gfChecker) statements(body []*gfStmt, scope *gfScope, init map[*gfBinding]bool, fn *gfFunction, loops int, top bool) (map[*gfBinding]bool, bool, error) {
	exits := false
	for _, s := range body {
		if exits {
			return nil, false, gfError(s.line, "unreachable sentence")
		}
		switch s.kind {
		case "record":
			if !top {
				return nil, false, gfError(s.line, "record declarations are only allowed at program level")
			}
		case "flow", "define", "host":
			if !top {
				return nil, false, gfError(s.line, "headers and function definitions are only allowed at program level")
			}
		case "requires", "ensures":
			return nil, false, gfError(s.line, "function contracts must appear at the start of a function body")
		case "let", "var", "const":
			if err := c.expression(s.exprs[0], scope, init); err != nil {
				return nil, false, err
			}
			b, err := c.declare(scope, s.name, s.kind != "const", s.line)
			if err != nil {
				return nil, false, err
			}
			s.binding = b
			c.equal(b.typ, s.exprs[0].typ, s.line)
			init[b] = true
		case "set", "increase", "decrease":
			b := scope.names[s.name]
			if b == nil {
				return nil, false, gfError(s.line, "unknown binding %q", s.name)
			}
			if !b.mutable {
				return nil, false, gfError(s.line, "cannot change immutable binding %q", s.name)
			}
			if !init[b] && s.kind != "set" {
				return nil, false, gfError(s.line, "binding %q may not be initialized", s.name)
			}
			if s.kind != "set" {
				op := "+"
				if s.kind == "decrease" {
					op = "-"
				}
				s.exprs[0] = &gfExpr{op: op, line: s.line, args: []*gfExpr{{op: "name", value: s.name, line: s.line}, s.exprs[0]}}
			}
			if err := c.expression(s.exprs[0], scope, init); err != nil {
				return nil, false, err
			}
			s.binding = b
			c.equal(b.typ, s.exprs[0].typ, s.line)
			if s.kind != "set" {
				c.restrict(b.typ, gfNumeric, s.line)
			}
			init[b] = true
		case "ask":
			if err := c.expression(s.exprs[0], scope, init); err != nil {
				return nil, false, err
			}
			c.restrict(s.exprs[0].typ, gfScalar, s.line)
			b := scope.names[s.name]
			if b == nil {
				var err error
				b, err = c.declare(scope, s.name, true, s.line)
				if err != nil {
					return nil, false, err
				}
			}
			if !b.mutable {
				return nil, false, gfError(s.line, "cannot ask into immutable binding %q", s.name)
			}
			s.binding = b
			c.restrict(b.typ, gfText, s.line)
			init[b] = true
		case "say", "expect", "return", "call":
			for _, e := range s.exprs {
				if err := c.expression(e, scope, init); err != nil {
					return nil, false, err
				}
				if s.kind == "say" || s.kind == "expect" {
					c.restrict(e.typ, gfScalar, s.line)
				} else if s.kind == "return" {
					c.restrict(e.typ, gfValue, s.line)
				}
			}
			switch s.kind {
			case "expect":
				c.restrict(s.exprs[0].typ, gfBool, s.line)
			case "return":
				if fn == nil {
					return nil, false, gfError(s.line, "return outside a function")
				}
				c.equal(fn.result, s.exprs[0].typ, s.line)
				exits = true
			}
		case "stop", "skip":
			if loops == 0 {
				return nil, false, gfError(s.line, "%s outside a loop", s.kind)
			}
			exits = true
		case "if":
			if err := c.expression(s.exprs[0], scope, init); err != nil {
				return nil, false, err
			}
			c.restrict(s.exprs[0].typ, gfBool, s.line)
			a, ax, err := c.statements(s.body, scope, gfCopyInit(init), fn, loops, false)
			if err != nil {
				return nil, false, err
			}
			b, bx, err := c.statements(s.other, scope, gfCopyInit(init), fn, loops, false)
			if err != nil {
				return nil, false, err
			}
			switch {
			case ax && bx:
				exits = true
			case ax:
				init = b
			case bx:
				init = a
			default:
				for name := range a {
					if !b[name] {
						delete(a, name)
					}
				}
				init = a
			}
		case "repeat":
			if err := c.expression(s.exprs[0], scope, init); err != nil {
				return nil, false, err
			}
			kind := gfBool
			if s.name == "count" {
				kind = gfInt
			} else if s.name == "auto" {
				kind = gfInt | gfBool
			}
			c.restrict(s.exprs[0].typ, kind, s.line)
			if _, _, err := c.statements(s.body, scope, gfCopyInit(init), fn, loops+1, false); err != nil {
				return nil, false, err
			}
		default:
			return nil, false, gfError(s.line, "unsupported sentence %q", s.kind)
		}
	}
	return init, exits, nil
}
func (c *gfChecker) expression(e *gfExpr, scope *gfScope, init map[*gfBinding]bool) error {
	if e.typ != nil {
		return nil
	}
	e.typ = c.newType(gfValue, e.line)
	for _, arg := range e.args {
		if err := c.expression(arg, scope, init); err != nil {
			return err
		}
	}
	switch e.op {
	case "qualifiedCall", "qualifiedConstruct":
		qualifiedName := e.qualifier + "." + e.value
		if target := c.moduleFunctions[qualifiedName]; target != "" && e.op == "qualifiedCall" {
			e.op, e.value, e.typ = "call", target, nil
			return c.expression(e, scope, init)
		}
		if target := c.moduleRecords[qualifiedName]; target != "" && e.op == "qualifiedConstruct" {
			e.op, e.value, e.typ = "construct", target, nil
			return c.expression(e, scope, init)
		}
		if c.moduleAliases[e.qualifier] {
			if e.op == "qualifiedConstruct" {
				return gfError(e.line, "source module %q does not export record %q", e.qualifier, e.value)
			}
			return gfError(e.line, "source module %q does not export function %q", e.qualifier, e.value)
		}
		pkg := c.goPackages[e.qualifier]
		if pkg == nil {
			return gfError(e.line, "unknown import alias %q", e.qualifier)
		}
		object := pkg.pkg.Scope().Lookup(e.value)
		function, ok := object.(*types.Func)
		if !ok || !function.Exported() {
			return gfError(e.line, "Go package %q has no exported function %q", pkg.path, e.value)
		}
		if e.op == "qualifiedConstruct" {
			return gfError(e.line, "Go functions do not accept named constructor arguments")
		}
		signature, ok := function.Type().(*types.Signature)
		if !ok || signature.Variadic() || signature.Params().Len() != len(e.args) || signature.Results().Len() != 1 {
			return gfError(e.line, "Go function %s.%s must have fixed scalar parameters and one scalar result", e.qualifier, e.value)
		}
		goFunction := &gfGoFunction{pkg: pkg, name: e.value}
		for i, arg := range e.args {
			paramType, ok := gfGoScalar(signature.Params().At(i).Type())
			if !ok {
				return gfError(e.line, "Go function %s.%s uses an unsupported parameter type", e.qualifier, e.value)
			}
			goFunction.params = append(goFunction.params, paramType)
			c.equal(arg.typ, c.newType(paramType, arg.line), e.line)
		}
		resultType, ok := gfGoScalar(signature.Results().At(0).Type())
		if !ok {
			return gfError(e.line, "Go function %s.%s uses an unsupported result type", e.qualifier, e.value)
		}
		goFunction.result = resultType
		e.goFunc = goFunction
		e.op = "goCall"
		e.typ.mask = resultType
	case "field":
		receiver := e.args[0].typ
		if receiver.record != nil {
			field, ok := receiver.record.fields[e.value]
			if !ok {
				return gfError(e.line, "record %q has no field %q", receiver.record.name, e.value)
			}
			e.field = &field
			e.typ.mask = field.typ
		} else {
			c.restrict(receiver, gfRecord, e.line)
			e.typ.mask = gfScalar
			c.fields = append(c.fields, gfPendingField{receiver: receiver, expr: e})
		}
	case "construct":
		record := c.records[e.value]
		if record == nil {
			return gfError(e.line, "unknown record type %q", e.value)
		}
		if err := c.recordConstructor(e, record); err != nil {
			return err
		}
	case "number":
		value := strings.TrimPrefix(e.value, "-")
		for i, ch := range value {
			if ch == '_' && (i == 0 || i+1 == len(value) || value[i-1] < '0' || value[i-1] > '9' || value[i+1] < '0' || value[i+1] > '9') {
				return gfError(e.line, "invalid number %q", e.value)
			}
		}
		value = strings.ReplaceAll(e.value, "_", "")
		if strings.ContainsAny(value, ".eE") {
			n, err := strconv.ParseFloat(value, 64)
			if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
				return gfError(e.line, "decimal is outside the float64 range")
			}
			e.value = strconv.FormatFloat(n, 'g', -1, 64)
			e.typ.mask = gfFloat
		} else {
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				return gfError(e.line, "whole number is outside the int64 range")
			}
			e.value = strconv.FormatInt(n, 10)
			e.typ.mask = gfInt
		}
	case "text", "interpolate":
		e.typ.mask = gfText
		for _, a := range e.args {
			c.restrict(a.typ, gfScalar, e.line)
		}
	case "bool":
		e.typ.mask = gfBool
	case "list":
		e.typ.mask = gfList
		for _, element := range e.args {
			c.constraint(e.line, []*gfType{e.typ, element.typ},
				[]int{gfIntList, gfInt}, []int{gfFloatList, gfFloat},
				[]int{gfTextList, gfText}, []int{gfBoolList, gfBool})
		}
	case "index":
		e.typ.mask = gfScalar
		c.restrict(e.args[1].typ, gfInt, e.line)
		c.constraint(e.line, []*gfType{e.args[0].typ, e.typ},
			[]int{gfIntList, gfInt}, []int{gfFloatList, gfFloat},
			[]int{gfTextList, gfText}, []int{gfBoolList, gfBool})
	case "name":
		b := scope.names[e.value]
		if b == nil {
			return gfError(e.line, "unknown binding %q (functions do not capture program bindings)", e.value)
		}
		if !init[b] {
			return gfError(e.line, "binding %q may not be initialized", e.value)
		}
		e.binding = b
		c.equal(e.typ, b.typ, e.line)
	case "call":
		f := c.functions[e.value]
		if f == nil {
			if record := c.records[e.value]; record != nil {
				e.op = "construct"
				return c.recordConstructor(e, record)
			}
			return gfError(e.line, "unknown function %q; native calls are not supported", e.value)
		}
		if len(e.args) != len(f.params) {
			return gfError(e.line, "function %q expects %d inputs, got %d", f.name, len(f.params), len(e.args))
		}
		e.function = f
		e.typ.mask = gfValue | gfVoid
		c.equal(e.typ, f.result, e.line)
		for i, a := range e.args {
			c.equal(a.typ, f.params[i].typ, e.line)
		}
	case "unary!", "even", "odd", "empty":
		e.typ.mask = gfBool
		mask := gfBool
		if e.op == "even" || e.op == "odd" {
			mask = gfInt
		}
		if e.op == "empty" {
			mask = gfText
		}
		c.restrict(e.args[0].typ, mask, e.line)
	case "unary+", "unary-":
		c.restrict(e.typ, gfNumeric, e.line)
		c.equal(e.typ, e.args[0].typ, e.line)
	case "&&", "||":
		e.typ.mask = gfBool
		for _, a := range e.args {
			c.restrict(a.typ, gfBool, e.line)
		}
	case "join":
		e.typ.mask = gfText
		for _, a := range e.args {
			c.restrict(a.typ, gfScalar, e.line)
		}
	case "+", "-", "*", "/", "%":
		pairs := [][]int{{gfInt, gfInt, gfInt}, {gfFloat, gfInt, gfFloat}, {gfInt, gfFloat, gfFloat}, {gfFloat, gfFloat, gfFloat}}
		if e.op == "/" {
			for i := range pairs {
				pairs[i][2] = gfFloat
			}
		}
		if e.op == "+" {
			for _, kind := range []int{gfInt, gfFloat, gfText, gfBool} {
				pairs = append(pairs, []int{gfText, kind, gfText}, []int{kind, gfText, gfText})
			}
		}
		c.constraint(e.line, []*gfType{e.args[0].typ, e.args[1].typ, e.typ}, pairs...)
	case "==", "!=", "<", ">", "<=", ">=":
		e.typ.mask = gfBool
		pairs := [][]int{{gfInt, gfInt}, {gfFloat, gfInt}, {gfInt, gfFloat}, {gfFloat, gfFloat}, {gfText, gfText}}
		if e.op == "==" || e.op == "!=" {
			pairs = append(pairs, []int{gfBool, gfBool})
		}
		c.constraint(e.line, []*gfType{e.args[0].typ, e.args[1].typ}, pairs...)
	default:
		return gfError(e.line, "unsupported expression %q", e.op)
	}
	return nil
}

func gfGoScalar(typ types.Type) (int, bool) {
	basic, ok := types.Unalias(typ).(*types.Basic)
	if !ok {
		return 0, false
	}
	switch basic.Kind() {
	case types.Int64:
		return gfInt, true
	case types.Float64:
		return gfFloat, true
	case types.String:
		return gfText, true
	case types.Bool:
		return gfBool, true
	default:
		return 0, false
	}
}

func (c *gfChecker) recordConstructor(e *gfExpr, record *gfRecordDef) error {
	if len(e.names) != len(e.args) {
		return gfError(e.line, "record %q constructor requires named fields", e.value)
	}
	seen := map[string]bool{}
	for i, name := range e.names {
		if name == "" {
			return gfError(e.line, "record %q constructor requires named fields", e.value)
		}
		field, ok := record.fields[name]
		if !ok {
			return gfError(e.line, "record %q has no field %q", e.value, name)
		}
		if seen[name] {
			return gfError(e.line, "duplicate value for record field %q", name)
		}
		seen[name] = true
		c.equal(e.args[i].typ, c.newType(field.typ, e.args[i].line), e.line)
	}
	if len(seen) != len(record.fields) {
		return gfError(e.line, "record %q requires values for all %d fields", e.value, len(record.fields))
	}
	e.typ.mask, e.typ.record = gfRecord, record
	return nil
}
func (c *gfChecker) solve() error {
	// Arc consistency propagates types through calls and recursive return paths.
	// Each pass removes a domain bit, so inference has a finite complexity bound.
	work := 0
	for {
		changed := false
		for _, constraint := range c.constraints {
			if len(constraint.types) != 2 {
				continue
			}
			a, b := constraint.types[0], constraint.types[1]
			if a.record != nil && b.record == nil && b.mask&gfRecord != 0 {
				b.mask, b.record = gfRecord, a.record
				changed = true
			}
			if b.record != nil && a.record == nil && a.mask&gfRecord != 0 {
				a.mask, a.record = gfRecord, b.record
				changed = true
			}
		}
		for _, pending := range c.fields {
			work += len(c.recordOrder)
			if work > 8_000_000 {
				return gfError(pending.expr.line, "type inference complexity exceeds the budget")
			}
			expression := pending.expr
			fieldTypes := 0
			var candidates []*gfRecordDef
			for _, record := range c.recordOrder {
				if pending.receiver.record != nil && pending.receiver.record != record {
					continue
				}
				field, ok := record.fields[expression.value]
				if ok && expression.typ.mask&field.typ != 0 {
					candidates = append(candidates, record)
					fieldTypes |= field.typ
				}
			}
			if len(candidates) == 0 {
				return gfError(expression.line, "no compatible record has field %q", expression.value)
			}
			mask := expression.typ.mask & fieldTypes
			if mask == 0 {
				return gfError(expression.line, "record field %q has an incompatible type", expression.value)
			}
			if mask != expression.typ.mask {
				expression.typ.mask = mask
				changed = true
			}
			if pending.receiver.record == nil && len(candidates) == 1 {
				pending.receiver.mask, pending.receiver.record = gfRecord, candidates[0]
				changed = true
			}
		}
		for _, constraint := range c.constraints {
			work += len(constraint.allowed)
			if work > 8_000_000 {
				return gfError(constraint.line, "type inference complexity exceeds the budget")
			}
			supported := make([]int, len(constraint.types))
			for _, row := range constraint.allowed {
				valid := true
				for i, t := range constraint.types {
					if t.mask&row[i] == 0 {
						valid = false
						break
					}
					if row[i] == gfRecord {
						for j, other := range constraint.types {
							if row[j] == gfRecord && t.record != nil && other.record != nil && t.record != other.record {
								valid = false
								break
							}
						}
					}
					if !valid {
						break
					}
				}
				if valid {
					for i, kind := range row {
						supported[i] |= kind
					}
				}
			}
			for i, t := range constraint.types {
				mask := t.mask & supported[i]
				if mask == 0 {
					return gfError(constraint.line, "incompatible types; bindings, parameters and returns require one consistent type")
				}
				if mask != t.mask {
					t.mask = mask
					changed = true
				}
			}
		}
		if !changed {
			break
		}
	}
	for _, t := range c.types {
		if t.mask&(t.mask-1) != 0 {
			return gfError(t.line, "cannot infer a unique type; call functions with concrete, consistent input types")
		}
	}
	for _, pending := range c.fields {
		if pending.receiver.record == nil {
			return gfError(pending.expr.line, "cannot infer which record contains field %q", pending.expr.value)
		}
		field := pending.receiver.record.fields[pending.expr.value]
		pending.expr.field = &field
		pending.expr.typ.mask = field.typ
	}
	return nil
}
