package flow

import (
	"fmt"
	"go/token"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type gfToken struct {
	text      string
	line, pos int
	kind      byte
}

type gfExpr struct {
	op, value string
	args      []*gfExpr
	names     []string
	line      int
	typ       *gfType
	binding   *gfBinding
	function  *gfFunction
	field     *gfRecordField
	qualifier string
	goFunc    *gfGoFunction
}

type gfRecordField struct {
	name, goName string
	typ          int
	line         int
}

type gfStmt struct {
	kind, name     string
	line           int
	exprs          []*gfExpr
	body, other    []*gfStmt
	requires       []*gfExpr
	ensures        []*gfExpr
	params         []string
	paramTypes     []int
	paramTypeNames []string
	resultType     int
	resultTypeName string
	fields         []gfRecordField
	exported       bool
	moduleID       string
	imports        []gfImport
	binding        *gfBinding
	function       *gfFunction
}

type gfImport struct {
	path, alias string
	goPackage   bool
	line        int
}

type gfParser struct {
	tokens           []gfToken
	at, depth, nodes int
	library          bool
}

func gfLex(source string) ([]gfToken, error) {
	if len(source) > 1<<20 {
		return nil, fmt.Errorf("gflow exceeds the 1 MiB source limit")
	}
	var out []gfToken
	line := 1
	for i := 0; i < len(source); {
		if len(out) > 30000 {
			return nil, fmt.Errorf("line %d: gflow token complexity exceeds the budget", line)
		}
		start, firstLine := i, line
		c := source[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r':
			i++
			continue
		case c == '#' || (c == '/' && i+1 < len(source) && source[i+1] == '/'):
			for i < len(source) && source[i] != '\n' {
				i++
			}
			continue
		case c == '\n' || c == '.':
			// Preserve the original separator for future field-access parsing.
			out = append(out, gfToken{text: "\n", line: line, pos: i, kind: c})
			if c == '\n' {
				line++
			}
			i++
			continue
		case c == '"':
			i++
			closed := false
			for i < len(source) {
				if source[i] == '\n' {
					return nil, fmt.Errorf("line %d: text cannot span lines", line)
				}
				if source[i] == '\\' {
					i += 2
					continue
				}
				if source[i] == '"' {
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("line %d: unterminated text", line)
			}
			out = append(out, gfToken{text: source[start:i], line: line, pos: start, kind: 's'})
		case c >= '0' && c <= '9':
			i++
			for i < len(source) && ((source[i] >= '0' && source[i] <= '9') || source[i] == '_') {
				i++
			}
			if i+1 < len(source) && source[i] == '.' && source[i+1] >= '0' && source[i+1] <= '9' {
				i++
				for i < len(source) && ((source[i] >= '0' && source[i] <= '9') || source[i] == '_') {
					i++
				}
			}
			if i < len(source) && (source[i] == 'e' || source[i] == 'E') {
				i++
				if i < len(source) && (source[i] == '+' || source[i] == '-') {
					i++
				}
				for i < len(source) && source[i] >= '0' && source[i] <= '9' {
					i++
				}
			}
			out = append(out, gfToken{text: source[start:i], line: line, pos: start, kind: 'n'})
		default:
			r, size := utf8.DecodeRuneInString(source[i:])
			if unicode.IsLetter(r) || r == '_' {
				i += size
				for i < len(source) {
					r, size = utf8.DecodeRuneInString(source[i:])
					if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
						break
					}
					i += size
				}
				out = append(out, gfToken{text: source[start:i], line: line, pos: start, kind: 'w'})
			} else if strings.ContainsRune("()[]+-*/%,=!<>:&|", r) {
				i += size
				if i < len(source) && (source[i] == '=' && strings.ContainsRune("=!<>", r) ||
					source[i] == c && (c == '&' || c == '|')) {
					i++
				}
				out = append(out, gfToken{text: source[start:i], line: line, pos: start})
			} else {
				return nil, fmt.Errorf("line %d: unsupported character %q", firstLine, r)
			}
		}
		if len(out) > 30000 {
			return nil, fmt.Errorf("line %d: gflow token complexity exceeds the budget", line)
		}
	}
	out = append(out, gfToken{text: "", line: line, pos: len(source)})
	return out, nil
}

func (p *gfParser) peek() gfToken    { return p.tokens[p.at] }
func (p *gfParser) is(s string) bool { return strings.EqualFold(p.peek().text, s) }
func (p *gfParser) take(s string) bool {
	if p.is(s) {
		p.at++
		return true
	}
	return false
}
func (p *gfParser) need(s string) error {
	if !p.take(s) {
		return p.fail("expected %q, found %q", s, p.peek().text)
	}
	return nil
}
func (p *gfParser) fail(message string, args ...any) error {
	return fmt.Errorf("line %d: %s", p.peek().line, fmt.Sprintf(message, args...))
}
func (p *gfParser) name() (string, error) {
	t := p.peek()
	if t.kind != 'w' || !gfValidName(t.text) {
		return "", p.fail("invalid or reserved name %q", t.text)
	}
	p.at++
	return t.text, nil
}
func gfValidName(name string) bool {
	if name == "" || strings.HasPrefix(name, "_") || strings.HasPrefix(name, "gf") ||
		strings.HasPrefix(name, "goFlow") || name == "runFlow" || reserved(name) || !token.IsIdentifier(name) {
		return false
	}
	switch strings.ToLower(name) {
	case "and", "or", "not", "is", "plus", "minus", "times", "divided", "multiplied", "modulo", "mod",
		"of", "then", "otherwise", "else", "end", "true", "false", "yes", "no", "nothing", "null",
		"be", "to", "with", "joined", "contains", "equals", "intent", "define", "let", "set", "if",
		"while", "repeat", "until", "return", "use", "new", "call", "require", "ensure", "attempt",
		"fail", "say", "print", "show", "for", "each", "in", "from", "by", "stop", "skip", "do",
		"var", "const", "func", "break", "continue", "go", "import", "package", "ask", "increase", "decrease",
		"expect", "assert", "flow", "give", "requires", "ensures", "as", "export":
		return false
	}
	return true
}
func (p *gfParser) newlines() {
	for p.take("\n") {
	}
}
func (p *gfParser) sentenceEnd() error {
	if !p.is("") && !p.is("\n") {
		return p.fail("unexpected %q; put each sentence on its own line", p.peek().text)
	}
	p.newlines()
	return nil
}
func (p *gfParser) block(top bool) ([]*gfStmt, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > 128 {
		return nil, p.fail("block complexity exceeds the budget")
	}
	p.newlines()
	var result []*gfStmt
	for !p.is("") && !p.is("end") && !p.is("otherwise") && !p.is("else") {
		s, err := p.statement()
		if err != nil {
			return nil, err
		}
		result = append(result, s)
		if err := p.sentenceEnd(); err != nil {
			return nil, err
		}
	}
	if top && !p.is("") {
		return nil, p.fail("unexpected block terminator %q", p.peek().text)
	}
	return result, nil
}
func (p *gfParser) closedBody() ([]*gfStmt, error) {
	p.take("do")
	p.take(":")
	if err := p.sentenceEnd(); err != nil {
		return nil, err
	}
	body, err := p.block(false)
	if err != nil {
		return nil, err
	}
	if err := p.need("end"); err != nil {
		return nil, err
	}
	for _, qualifier := range []string{"if", "repeat", "while", "for", "define", "func", "function"} {
		if p.take(qualifier) {
			break
		}
	}
	return body, nil
}
func (p *gfParser) statement() (*gfStmt, error) {
	p.nodes++
	if p.nodes > 10000 {
		return nil, p.fail("statement complexity exceeds the budget")
	}
	t := p.peek()
	p.at++
	s := &gfStmt{kind: strings.ToLower(t.text), line: t.line}
	var err error
	if s.kind == "export" || p.library && s.kind == "host" {
		if s.kind == "export" {
			s.exported = true
			if p.take("record") {
				s.kind = "record"
				if err = p.recordDeclaration(s); err != nil {
					return nil, err
				}
				return s, nil
			}
			if err = p.need("define"); err != nil {
				return nil, err
			}
			s.kind = "define"
		}
		if s.kind == "host" || s.kind == "define" && p.library {
			if err = p.typedSignature(s); err != nil {
				return nil, err
			}
		} else {
			s.name, err = p.name()
			if err == nil {
				s.params, err = p.untypedParameters()
			}
		}
		if err == nil && s.kind == "define" {
			s.body, err = p.closedBody()
		}
		return s, err
	}
	if s.kind == "use" {
		importSpec, err := p.importDeclaration(t.line)
		if err != nil {
			return nil, err
		}
		s.imports = []gfImport{importSpec}
		return s, nil
	}
	if s.kind == "record" && p.peek().kind == 'w' {
		err = p.recordDeclaration(s)
		return s, err
	}
	switch s.kind {
	case "flow":
		if p.peek().kind != 's' {
			return nil, p.fail("flow requires a quoted name")
		}
		s.name, err = strconv.Unquote(p.peek().text)
		p.at++
	case "let", "var", "const":
		s.name, err = p.name()
		if err != nil {
			break
		}
		if p.take("be") {
			if p.take("equal") {
				err = p.need("to")
			}
		} else {
			err = p.need("=")
		}
		if err == nil {
			s.exprs, err = p.oneExpression()
		}
	case "set":
		s.name, err = p.name()
		if err == nil {
			err = p.need("to")
		}
		if err == nil {
			s.exprs, err = p.oneExpression()
		}
	case "increase", "decrease":
		s.name, err = p.name()
		if err == nil {
			err = p.need("by")
		}
		if err == nil {
			s.exprs, err = p.oneExpression()
		}
	case "say", "print", "show":
		s.kind = "say"
		for {
			e, eerr := p.expression(1)
			if eerr != nil {
				err = eerr
				break
			}
			s.exprs = append(s.exprs, e)
			if !p.take(",") {
				break
			}
		}
	case "ask":
		s.exprs, err = p.oneExpression()
		if err == nil {
			err = p.need("into")
		}
		if err == nil {
			s.name, err = p.name()
		}
	case "expect", "assert", "return", "requires", "ensures":
		if s.kind == "assert" {
			s.kind = "expect"
		}
		s.exprs, err = p.oneExpression()
	case "give":
		s.kind = "return"
		err = p.need("back")
		if err == nil {
			s.exprs, err = p.oneExpression()
		}
	case "stop", "break":
		s.kind = "stop"
	case "skip", "continue":
		s.kind = "skip"
	case "if":
		return p.ifStatement(s)
	case "repeat", "for", "while":
		s.kind = "repeat"
		if strings.EqualFold(t.text, "while") || p.take("while") {
			s.name = "while"
		} else if p.take("until") {
			s.name = "until"
		} else {
			s.name = "count"
		}
		s.exprs, err = p.oneExpression()
		if err == nil && s.name == "count" {
			if !p.take("times") {
				if strings.EqualFold(t.text, "repeat") {
					err = p.fail("counted repeat requires 'times'")
				} else {
					s.name = "auto"
				}
			}
		}
		if err == nil {
			s.body, err = p.closedBody()
		}
	case "define", "func":
		s.kind = "define"
		s.name, err = p.name()
		if err != nil {
			break
		}
		s.params, err = p.untypedParameters()
		if len(s.params) > 64 {
			err = p.fail("function has more than 64 parameters")
		}
		if err == nil {
			s.body, err = p.closedBody()
		}
	default:
		p.at--
		if t.kind == 'w' && p.at+1 < len(p.tokens) && p.tokens[p.at+1].text == "=" {
			s.kind = "set"
			s.name, err = p.name()
			if err == nil {
				err = p.need("=")
			}
			if err == nil {
				s.exprs, err = p.oneExpression()
			}
		} else {
			s.kind = "call"
			s.exprs, err = p.oneExpression()
			if err == nil && s.exprs[0].op != "call" {
				err = p.fail("sentence has no effect or is unsupported")
			}
		}
	}
	return s, err
}

func (p *gfParser) untypedParameters() ([]string, error) {
	var params []string
	var err error
	if p.take("(") {
		if !p.take(")") {
			for {
				var name string
				name, err = p.name()
				if err != nil {
					break
				}
				params = append(params, name)
				if !p.take(",") {
					err = p.need(")")
					break
				}
			}
		}
	} else if p.take("with") {
		for {
			var name string
			name, err = p.name()
			if err != nil {
				break
			}
			params = append(params, name)
			if !p.take("and") {
				break
			}
		}
	}
	return params, err
}

func (p *gfParser) importDeclaration(line int) (gfImport, error) {
	spec := gfImport{line: line}
	if p.take("go") {
		spec.goPackage = true
	}
	if p.peek().kind != 's' {
		return spec, p.fail("use requires a quoted module or Go package path")
	}
	path, err := strconv.Unquote(p.peek().text)
	if err != nil || strings.TrimSpace(path) == "" {
		return spec, p.fail("use requires a nonempty quoted path")
	}
	spec.path = path
	p.at++
	if err := p.need("as"); err != nil {
		return spec, err
	}
	spec.alias, err = p.name()
	if err != nil {
		return spec, err
	}
	return spec, nil
}

func (p *gfParser) recordDeclaration(s *gfStmt) error {
	var err error
	s.name, err = p.name()
	if err != nil {
		return err
	}
	if err = p.sentenceEnd(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for !p.is("") && !p.is("end") {
		line := p.peek().line
		name, err := p.name()
		if err != nil {
			return err
		}
		if seen[name] {
			return gfError(line, "duplicate record field %q", name)
		}
		seen[name] = true
		if err = p.need(":"); err != nil {
			return err
		}
		typ, typeName, err := p.scalarType()
		if err != nil {
			return err
		}
		if typ&gfScalar == 0 || typeName != "" {
			return gfError(line, "record fields require a scalar type")
		}
		p.nodes++
		if p.nodes > 10000 {
			return p.fail("statement complexity exceeds the budget")
		}
		s.fields = append(s.fields, gfRecordField{name: name, typ: typ, line: line})
		if err = p.sentenceEnd(); err != nil {
			return err
		}
	}
	return p.need("end")
}

func (p *gfParser) typedSignature(s *gfStmt) error {
	var err error
	s.name, err = p.name()
	if err != nil {
		return err
	}
	if !token.IsExported(s.name) {
		return p.fail("exported and host function names must begin with an uppercase letter")
	}
	if err := p.need("("); err != nil {
		return err
	}
	if !p.take(")") {
		for {
			name, err := p.name()
			if err != nil {
				return err
			}
			if err = p.need(":"); err != nil {
				return err
			}
			typ, typeName, err := p.scalarType()
			if err != nil {
				return err
			}
			s.params = append(s.params, name)
			s.paramTypes = append(s.paramTypes, typ)
			s.paramTypeNames = append(s.paramTypeNames, typeName)
			if len(s.params) > 64 {
				return p.fail("function has more than 64 parameters")
			}
			if !p.take(",") {
				if err = p.need(")"); err != nil {
					return err
				}
				break
			}
		}
	}
	if err = p.need("returns"); err != nil {
		return err
	}
	s.resultType, s.resultTypeName, err = p.scalarType()
	return err
}

func (p *gfParser) scalarType() (int, string, error) {
	list := p.take("list")
	if list {
		if err := p.need("of"); err != nil {
			return 0, "", err
		}
	}
	var typ int
	var typeName string
	switch strings.ToLower(p.peek().text) {
	case "whole":
		typ = gfInt
	case "decimal":
		typ = gfFloat
	case "text":
		typ = gfText
	case "boolean":
		typ = gfBool
	default:
		if p.peek().kind != 'w' || !gfValidName(p.peek().text) || list {
			return 0, "", p.fail("expected scalar type or record type")
		}
		typ, typeName = gfRecord, p.peek().text
		if p.at+2 < len(p.tokens) {
			dot, member := p.tokens[p.at+1], p.tokens[p.at+2]
			if dot.kind == '.' && p.tokens[p.at].pos+len(p.tokens[p.at].text) == dot.pos &&
				dot.pos+1 == member.pos && member.kind == 'w' && token.IsIdentifier(member.text) {
				typeName += "." + member.text
				p.at += 2
			}
		}
	}
	p.at++
	if list {
		typ = gfListType(typ)
	}
	return typ, typeName, nil
}
func (p *gfParser) ifStatement(s *gfStmt) (*gfStmt, error) {
	var err error
	s.exprs, err = p.oneExpression()
	if err != nil {
		return nil, err
	}
	if p.take("then") && !p.is("\n") && !p.is("") {
		s.name = "inline"
		child, err := p.statement()
		if err != nil {
			return nil, err
		}
		s.body = []*gfStmt{child}
		saved := p.at
		p.newlines()
		if p.take("otherwise") || p.take("else") {
			child, err = p.statement()
			if err != nil {
				return nil, err
			}
			s.other = []*gfStmt{child}
		} else {
			p.at = saved
		}
		return s, nil
	}
	p.take("do")
	p.take(":")
	if err = p.sentenceEnd(); err != nil {
		return nil, err
	}
	s.body, err = p.block(false)
	if err != nil {
		return nil, err
	}
	if p.take("otherwise") || p.take("else") {
		if p.take("if") {
			child := &gfStmt{kind: "if", line: p.peek().line}
			child, err = p.ifStatement(child)
			if err != nil {
				return nil, err
			}
			s.other = []*gfStmt{child}
			// A block else-if consumes the common closing end.
			if child.name == "inline" {
				if err = p.sentenceEnd(); err != nil {
					return nil, err
				}
				err = p.need("end")
				p.take("if")
			}
			return s, err
		}
		if err = p.sentenceEnd(); err != nil {
			return nil, err
		}
		s.other, err = p.block(false)
		if err != nil {
			return nil, err
		}
	}
	err = p.need("end")
	p.take("if")
	return s, err
}
func (p *gfParser) oneExpression() ([]*gfExpr, error) {
	e, err := p.expression(1)
	if err != nil {
		return nil, err
	}
	return []*gfExpr{e}, nil
}

type gfOperator struct {
	words      []string
	op         string
	precedence int
}

var gfOperators = []gfOperator{
	{[]string{"is", "greater", "than", "or", "equal", "to"}, ">=", 3},
	{[]string{"is", "less", "than", "or", "equal", "to"}, "<=", 3},
	{[]string{"is", "not", "equal", "to"}, "!=", 3},
	{[]string{"is", "equal", "to"}, "==", 3},
	{[]string{"is", "greater", "than"}, ">", 3},
	{[]string{"is", "less", "than"}, "<", 3},
	{[]string{"is", "at", "least"}, ">=", 3},
	{[]string{"is", "at", "most"}, "<=", 3},
	{[]string{"is", "not"}, "!=", 3},
	{[]string{"multiplied", "by"}, "*", 5},
	{[]string{"divided", "by"}, "/", 5},
	{[]string{"joined", "with"}, "join", 4},
	{[]string{"or"}, "||", 1}, {[]string{"||"}, "||", 1},
	{[]string{"and"}, "&&", 2}, {[]string{"&&"}, "&&", 2},
	{[]string{"is"}, "==", 3}, {[]string{"equals"}, "==", 3},
	{[]string{"=="}, "==", 3}, {[]string{"!="}, "!=", 3},
	{[]string{"<"}, "<", 3}, {[]string{">"}, ">", 3},
	{[]string{"<="}, "<=", 3}, {[]string{">="}, ">=", 3},
	{[]string{"plus"}, "+", 4}, {[]string{"+"}, "+", 4},
	{[]string{"minus"}, "-", 4}, {[]string{"-"}, "-", 4},
	{[]string{"times"}, "*", 5}, {[]string{"*"}, "*", 5},
	{[]string{"/"}, "/", 5}, {[]string{"modulo"}, "%", 5},
	{[]string{"mod"}, "%", 5}, {[]string{"%"}, "%", 5},
}

func (p *gfParser) matches(words []string) bool {
	for i, word := range words {
		if p.at+i >= len(p.tokens) || !strings.EqualFold(p.tokens[p.at+i].text, word) {
			return false
		}
	}
	return true
}
func (p *gfParser) expression(min int) (*gfExpr, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > 128 {
		return nil, p.fail("expression complexity exceeds the budget")
	}
	start := p.peek()
	p.at++
	e := &gfExpr{line: start.line}
	switch {
	case start.kind == 'n':
		e.op, e.value = "number", start.text
	case start.kind == 's':
		var err error
		e, err = p.textExpression(start)
		if err != nil {
			return nil, err
		}
	case strings.EqualFold(start.text, "true") || strings.EqualFold(start.text, "yes"):
		e.op, e.value = "bool", "true"
	case strings.EqualFold(start.text, "false") || strings.EqualFold(start.text, "no"):
		e.op, e.value = "bool", "false"
	case start.text == "(":
		var err error
		e, err = p.expression(1)
		if err != nil {
			return nil, err
		}
		if err = p.need(")"); err != nil {
			return nil, err
		}
	case start.text == "[":
		e.op = "list"
		if !p.take("]") {
			for {
				item, err := p.expression(1)
				if err != nil {
					return nil, err
				}
				e.args = append(e.args, item)
				if !p.take(",") {
					if err := p.need("]"); err != nil {
						return nil, err
					}
					break
				}
			}
		}
	case start.text == "-" || start.text == "+" || start.text == "!" || strings.EqualFold(start.text, "not"):
		op := start.text
		if strings.EqualFold(op, "not") {
			op = "!"
		}
		arg, err := p.expression(6)
		if err != nil {
			return nil, err
		}
		// Parse the minimum int64 directly rather than first overflowing its magnitude.
		if op == "-" && arg.op == "number" && !strings.HasPrefix(arg.value, "-") {
			e.op, e.value = "number", "-"+arg.value
		} else {
			e.op, e.args = "unary"+op, []*gfExpr{arg}
		}
	case strings.EqualFold(start.text, "call"):
		name, err := p.name()
		if err != nil {
			return nil, err
		}
		e.op, e.value = "call", name
		if p.take("with") {
			for {
				arg, err := p.expression(3)
				if err != nil {
					return nil, err
				}
				e.args = append(e.args, arg)
				if !p.take("and") {
					break
				}
			}
		}
	case start.kind == 'w' && gfValidName(start.text):
		e.op, e.value = "name", start.text
		if p.take("(") {
			e.op = "call"
			if !p.take(")") {
				named := false
				for {
					name := ""
					if p.peek().kind == 'w' && p.at+1 < len(p.tokens) && p.tokens[p.at+1].text == ":" {
						if !gfValidName(p.peek().text) {
							return nil, p.fail("invalid record field name %q", p.peek().text)
						}
						name = p.peek().text
						p.at += 2
						if len(e.args) > 0 && !named {
							return nil, p.fail("constructor arguments must all be named")
						}
						named = true
					} else if named {
						return nil, p.fail("constructor arguments must all be named")
					}
					arg, err := p.expression(1)
					if err != nil {
						return nil, err
					}
					e.args = append(e.args, arg)
					e.names = append(e.names, name)
					if !p.take(",") {
						if err := p.need(")"); err != nil {
							return nil, err
						}
						break
					}
				}
				if named {
					e.op = "construct"
				}
			}
		}
	default:
		return nil, fmt.Errorf("line %d: expected a scalar expression, found %q", start.line, start.text)
	}
	p.nodes++
	for {
		if e.op == "field" && p.take("(") {
			qualifier := e.args[0]
			if qualifier.op != "name" {
				return nil, p.fail("qualified calls require an import alias")
			}
			args, names, err := p.callArguments()
			if err != nil {
				return nil, err
			}
			op := "qualifiedCall"
			if len(names) > 0 && names[0] != "" {
				op = "qualifiedConstruct"
			}
			e = &gfExpr{op: op, value: e.value, qualifier: qualifier.value, args: args, names: names, line: start.line}
			p.nodes++
			continue
		}
		if p.at > 0 && p.at+1 < len(p.tokens) {
			previous, dot, field := p.tokens[p.at-1], p.peek(), p.tokens[p.at+1]
			if dot.kind == '.' && previous.kind == 'w' && field.kind == 'w' &&
				previous.pos+len(previous.text) == dot.pos && dot.pos+1 == field.pos &&
				token.IsIdentifier(field.text) && field.text != "_" {
				p.at += 2
				e = &gfExpr{op: "field", value: field.text, args: []*gfExpr{e}, line: start.line}
				p.nodes++
				if p.nodes > 10000 {
					return nil, p.fail("expression complexity exceeds the budget")
				}
				continue
			}
		}
		if p.take("[") {
			index, err := p.expression(1)
			if err != nil {
				return nil, err
			}
			if err := p.need("]"); err != nil {
				return nil, err
			}
			e = &gfExpr{op: "index", args: []*gfExpr{e, index}, line: start.line}
			p.nodes++
			continue
		}
		if p.matches([]string{"is", "even"}) || p.matches([]string{"is", "odd"}) || p.matches([]string{"is", "empty"}) {
			op := strings.ToLower(p.tokens[p.at+1].text)
			p.at += 2
			e = &gfExpr{op: op, args: []*gfExpr{e}, line: start.line}
			p.nodes++
			continue
		}
		var found *gfOperator
		for i := range gfOperators {
			op := &gfOperators[i]
			if op.precedence >= min && p.matches(op.words) {
				// A trailing "times" closes a counted loop header.
				if op.words[0] == "times" && p.at+1 < len(p.tokens) &&
					(p.tokens[p.at+1].text == "\n" || strings.EqualFold(p.tokens[p.at+1].text, "do") || p.tokens[p.at+1].text == ":") {
					continue
				}
				found = op
				break
			}
		}
		if found == nil {
			break
		}
		p.at += len(found.words)
		right, err := p.expression(found.precedence + 1)
		if err != nil {
			return nil, err
		}
		e = &gfExpr{op: found.op, args: []*gfExpr{e, right}, line: start.line}
		p.nodes++
	}
	if p.nodes > 10000 {
		return nil, p.fail("expression complexity exceeds the budget")
	}
	if p.peek().pos-start.pos > 4096 {
		return nil, fmt.Errorf("line %d: expression exceeds the 4 KiB limit", start.line)
	}
	return e, nil
}

func (p *gfParser) callArguments() ([]*gfExpr, []string, error) {
	var args []*gfExpr
	var names []string
	named := false
	if p.take(")") {
		return args, names, nil
	}
	for {
		name := ""
		if p.peek().kind == 'w' && p.at+1 < len(p.tokens) && p.tokens[p.at+1].text == ":" {
			if !gfValidName(p.peek().text) {
				return nil, nil, p.fail("invalid record field name %q", p.peek().text)
			}
			name = p.peek().text
			p.at += 2
			named = true
		} else if named {
			return nil, nil, p.fail("constructor arguments must all be named")
		}
		arg, err := p.expression(1)
		if err != nil {
			return nil, nil, err
		}
		args = append(args, arg)
		names = append(names, name)
		if !p.take(",") {
			if err := p.need(")"); err != nil {
				return nil, nil, err
			}
			break
		}
	}
	return args, names, nil
}
func (p *gfParser) textExpression(t gfToken) (*gfExpr, error) {
	raw := t.text[1 : len(t.text)-1]
	var args []*gfExpr
	var segment strings.Builder
	flush := func() error {
		value, err := strconv.Unquote(`"` + segment.String() + `"`)
		if err != nil {
			return fmt.Errorf("line %d: invalid text escape: %w", t.line, err)
		}
		args = append(args, &gfExpr{op: "text", value: value, line: t.line})
		segment.Reset()
		return nil
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' {
			if i+1 >= len(raw) {
				return nil, fmt.Errorf("line %d: invalid text escape", t.line)
			}
			if raw[i+1] == '{' {
				segment.WriteByte('{')
			} else {
				segment.WriteByte(raw[i])
				segment.WriteByte(raw[i+1])
			}
			i++
			continue
		}
		if raw[i] != '{' {
			segment.WriteByte(raw[i])
			continue
		}
		if err := flush(); err != nil {
			return nil, err
		}
		end := i + 1
		for end < len(raw) && raw[end] != '}' {
			end++
		}
		if end == len(raw) {
			return nil, fmt.Errorf("line %d: unclosed text interpolation", t.line)
		}
		tokens, err := gfLex(raw[i+1 : end])
		if err != nil {
			return nil, err
		}
		for j := range tokens {
			tokens[j].line = t.line
		}
		child := &gfParser{tokens: tokens, depth: p.depth, nodes: p.nodes}
		e, err := child.expression(1)
		if err != nil {
			return nil, err
		}
		if !child.is("") {
			return nil, child.fail("unexpected token in text interpolation")
		}
		p.nodes = child.nodes
		args = append(args, e)
		i = end
	}
	if err := flush(); err != nil {
		return nil, err
	}
	if len(args) == 1 {
		return args[0], nil
	}
	return &gfExpr{op: "interpolate", args: args, line: t.line}, nil
}
