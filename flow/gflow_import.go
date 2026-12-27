package flow

import (
	"fmt"
	"go/token"
	"path"
	"strings"
)

type gfModuleExports struct {
	statements []*gfStmt
	functions  map[string]string
	records    map[string]string
}

type gfImportResolver struct {
	options       GFlowOptions
	allowed       map[string]bool
	goPackages    map[string]*gfGoPackage
	moduleFuncs   map[string]string
	moduleRecords map[string]string
	stack         map[string]bool
	moduleCache   map[string]gfModuleExports
	nextModule    int
	totalSource   int
	moduleCount   int
}

func gfResolveImports(body []*gfStmt, options GFlowOptions, rootSourceSize int) ([]*gfStmt, map[string]*gfGoPackage, map[string]string, map[string]string, error) {
	resolver := &gfImportResolver{
		options:       options,
		allowed:       map[string]bool{},
		goPackages:    map[string]*gfGoPackage{},
		moduleFuncs:   map[string]string{},
		moduleRecords: map[string]string{},
		stack:         map[string]bool{},
		moduleCache:   map[string]gfModuleExports{},
		totalSource:   rootSourceSize,
	}
	for _, packagePath := range options.GoPackages {
		if packagePath == "" || strings.ContainsAny(packagePath, `" \`) || path.Clean(packagePath) != packagePath {
			return nil, nil, nil, nil, fmt.Errorf("invalid Go package allowlist entry %q", packagePath)
		}
		resolver.allowed[packagePath] = true
	}
	resolved, err := resolver.resolveBody(body, options.SourceName, true)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return resolved, resolver.goPackages, resolver.moduleFuncs, resolver.moduleRecords, nil
}

func (r *gfImportResolver) resolveBody(body []*gfStmt, from string, publish bool) ([]*gfStmt, error) {
	var result []*gfStmt
	included := map[string]bool{}
	aliases := map[string]gfModuleExports{}
	goAliases := map[string]*gfGoPackage{}
	for _, statement := range body {
		if statement.kind != "use" {
			result = append(result, statement)
			continue
		}
		spec := statement.imports[0]
		if !token.IsIdentifier(spec.alias) || !gfValidName(spec.alias) || strings.HasPrefix(spec.alias, "gf") ||
			strings.HasPrefix(spec.alias, "goFlow") {
			return nil, gfError(spec.line, "import alias %q conflicts with compiler names", spec.alias)
		}
		if _, exists := aliases[spec.alias]; exists || goAliases[spec.alias] != nil {
			return nil, gfError(spec.line, "duplicate import alias %q", spec.alias)
		}
		if spec.goPackage {
			if !r.allowed[spec.path] {
				return nil, gfError(spec.line, "Go package %q is not explicitly allowlisted", spec.path)
			}
			gfImportMu.Lock()
			pkg, err := gfImports.Import(spec.path)
			gfImportMu.Unlock()
			if err != nil {
				return nil, gfError(spec.line, "cannot load allowlisted Go package %q", spec.path)
			}
			goName := fmt.Sprintf("gfGoPkg%d", len(r.goPackages))
			goPackage := &gfGoPackage{alias: spec.alias, goName: goName, path: spec.path, pkg: pkg}
			r.goPackages[goName] = goPackage
			goAliases[spec.alias] = goPackage
			continue
		}
		if r.options.ResolveModule == nil {
			return nil, gfError(spec.line, "source module imports require a module resolver")
		}
		moduleName, moduleSource, err := r.options.ResolveModule(from, spec.path)
		if err != nil {
			return nil, gfError(spec.line, "resolve source module %q: %v", spec.path, err)
		}
		if moduleName == "" {
			return nil, gfError(spec.line, "module resolver returned an empty module identity")
		}
		if r.stack[moduleName] {
			return nil, gfError(spec.line, "source module import cycle includes %q", spec.path)
		}
		if cached, ok := r.moduleCache[moduleName]; ok {
			aliases[spec.alias] = cached
			result = gfAppendModule(result, cached.statements, included)
			continue
		}
		r.totalSource += len(moduleSource)
		r.moduleCount++
		if r.totalSource > 4<<20 || r.moduleCount > 64 {
			return nil, gfError(spec.line, "source module import budget exceeded")
		}
		moduleTokens, err := gfLex(moduleSource)
		if err != nil {
			return nil, gfError(spec.line, "module %q: %v", spec.path, err)
		}
		parser := &gfParser{tokens: moduleTokens, library: true}
		moduleBody, err := parser.block(true)
		if err != nil {
			return nil, gfError(spec.line, "module %q: %v", spec.path, err)
		}
		var exports int
		for _, declaration := range moduleBody {
			if declaration.kind == "define" || declaration.kind == "record" {
				if declaration.exported {
					exports++
				}
				continue
			}
			if declaration.kind != "use" && declaration.kind != "flow" {
				return nil, gfError(spec.line, "module %q may contain only imports, records, and functions", spec.path)
			}
		}
		if exports == 0 {
			return nil, gfError(spec.line, "module %q must export a function or record", spec.path)
		}
		moduleID := r.nextModule
		r.nextModule++
		r.stack[moduleName] = true
		nested, err := r.resolveBody(moduleBody, moduleName, false)
		delete(r.stack, moduleName)
		if err != nil {
			return nil, err
		}
		moduleExports, err := r.namespaceModule(nested, moduleID, spec.line)
		if err != nil {
			return nil, err
		}
		r.moduleCache[moduleName] = moduleExports
		aliases[spec.alias] = moduleExports
		result = gfAppendModule(result, moduleExports.statements, included)
	}
	for _, statement := range result {
		if statement.moduleID == "" {
			if err := gfRewriteModuleReferences(statement, aliases, goAliases); err != nil {
				return nil, err
			}
		}
	}
	if publish {
		for alias, module := range aliases {
			for name, internal := range module.functions {
				r.moduleFuncs[alias+"."+name] = internal
			}
			for name, internal := range module.records {
				r.moduleRecords[alias+"."+name] = internal
			}
		}
	}
	return result, nil
}

func gfAppendModule(body, module []*gfStmt, included map[string]bool) []*gfStmt {
	newModules := map[string]bool{}
	for _, statement := range module {
		if statement.moduleID != "" && included[statement.moduleID] {
			continue
		}
		if statement.moduleID != "" {
			newModules[statement.moduleID] = true
		}
		body = append(body, statement)
	}
	for moduleID := range newModules {
		included[moduleID] = true
	}
	return body
}

func (r *gfImportResolver) namespaceModule(body []*gfStmt, moduleID, importLine int) (gfModuleExports, error) {
	prefix := fmt.Sprintf("GFlowModule%d", moduleID)
	functionNames := map[string]string{}
	recordNames := map[string]string{}
	for _, statement := range body {
		if statement.moduleID != "" {
			continue
		}
		switch statement.kind {
		case "define":
			functionNames[statement.name] = fmt.Sprintf("gfModule%d_%s", moduleID, statement.name)
		case "record":
			recordNames[statement.name] = prefix + statement.name
		}
	}
	exports := gfModuleExports{functions: map[string]string{}, records: map[string]string{}}
	for _, statement := range body {
		if statement.kind == "use" {
			continue
		}
		if statement.moduleID != "" {
			exports.statements = append(exports.statements, statement)
			continue
		}
		if statement.kind == "flow" {
			continue
		}
		if statement.kind != "define" && statement.kind != "record" {
			return exports, gfError(importLine, "source modules cannot declare host functions or executable statements")
		}
		oldName := statement.name
		if statement.kind == "define" {
			statement.name = functionNames[oldName]
			statement.moduleID = prefix
			if statement.exported {
				exports.functions[oldName] = statement.name
			}
			statement.exported = false
			for i, name := range statement.paramTypeNames {
				if mapped := recordNames[name]; mapped != "" {
					statement.paramTypeNames[i] = mapped
				}
			}
			if mapped := recordNames[statement.resultTypeName]; mapped != "" {
				statement.resultTypeName = mapped
			}
			for _, nested := range statement.body {
				gfRewriteLocalNames(nested, functionNames, recordNames)
			}
		} else {
			statement.name = recordNames[oldName]
			statement.moduleID = prefix
			if statement.exported {
				exports.records[oldName] = statement.name
			}
			statement.exported = false
		}
		exports.statements = append(exports.statements, statement)
	}
	return exports, nil
}

func gfRewriteLocalNames(statement *gfStmt, functions, records map[string]string) {
	for _, expression := range statement.exprs {
		gfRewriteExprNames(expression, functions, records)
	}
	for _, expression := range statement.requires {
		gfRewriteExprNames(expression, functions, records)
	}
	for _, expression := range statement.ensures {
		gfRewriteExprNames(expression, functions, records)
	}
	for _, nested := range statement.body {
		gfRewriteLocalNames(nested, functions, records)
	}
	for _, nested := range statement.other {
		gfRewriteLocalNames(nested, functions, records)
	}
}

func gfRewriteExprNames(expression *gfExpr, functions, records map[string]string) {
	if expression.op == "call" || expression.op == "construct" {
		if mapped := functions[expression.value]; mapped != "" {
			expression.value = mapped
		} else if mapped := records[expression.value]; mapped != "" {
			expression.value = mapped
		}
	}
	for _, argument := range expression.args {
		gfRewriteExprNames(argument, functions, records)
	}
}

func gfRewriteModuleReferences(statement *gfStmt, aliases map[string]gfModuleExports, goAliases map[string]*gfGoPackage) error {
	for i, typeName := range statement.paramTypeNames {
		rewritten, err := gfRewriteModuleType(typeName, aliases, statement.line)
		if err != nil {
			return err
		}
		statement.paramTypeNames[i] = rewritten
	}
	resultType, err := gfRewriteModuleType(statement.resultTypeName, aliases, statement.line)
	if err != nil {
		return err
	}
	statement.resultTypeName = resultType
	for _, expression := range statement.exprs {
		if err := gfRewriteModuleExpr(expression, aliases, goAliases); err != nil {
			return err
		}
	}
	for _, expression := range statement.requires {
		if err := gfRewriteModuleExpr(expression, aliases, goAliases); err != nil {
			return err
		}
	}
	for _, expression := range statement.ensures {
		if err := gfRewriteModuleExpr(expression, aliases, goAliases); err != nil {
			return err
		}
	}
	for _, nested := range statement.body {
		if err := gfRewriteModuleReferences(nested, aliases, goAliases); err != nil {
			return err
		}
	}
	for _, nested := range statement.other {
		if err := gfRewriteModuleReferences(nested, aliases, goAliases); err != nil {
			return err
		}
	}
	return nil
}

func gfRewriteModuleType(typeName string, aliases map[string]gfModuleExports, line int) (string, error) {
	alias, name, ok := strings.Cut(typeName, ".")
	if !ok {
		return typeName, nil
	}
	if module, exists := aliases[alias]; exists {
		if record := module.records[name]; record != "" {
			return record, nil
		}
		return "", gfError(line, "source module %q does not export record %q", alias, name)
	}
	return typeName, nil
}

func gfRewriteModuleExpr(expression *gfExpr, aliases map[string]gfModuleExports, goAliases map[string]*gfGoPackage) error {
	if expression.op == "qualifiedCall" || expression.op == "qualifiedConstruct" {
		module, ok := aliases[expression.qualifier]
		if ok {
			if name := module.functions[expression.value]; name != "" && expression.op == "qualifiedCall" {
				expression.op, expression.value = "call", name
			} else if name := module.records[expression.value]; name != "" && expression.op == "qualifiedConstruct" {
				expression.op, expression.value = "call", name
			} else if expression.op == "qualifiedConstruct" {
				return gfError(expression.line, "source module %q does not export record %q", expression.qualifier, expression.value)
			} else {
				return gfError(expression.line, "source module %q does not export function %q", expression.qualifier, expression.value)
			}
		}
		if pkg := goAliases[expression.qualifier]; pkg != nil {
			expression.qualifier = pkg.goName
		}
	}
	for _, argument := range expression.args {
		if err := gfRewriteModuleExpr(argument, aliases, goAliases); err != nil {
			return err
		}
	}
	return nil
}
