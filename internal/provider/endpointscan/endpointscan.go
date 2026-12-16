// Package endpointscan is the static half of the endpoint allow-list (PRD FR-REC-02): it reads a
// provider package's source and fails when the code builds a request path, or names a URL, that is
// not on the provider's allow-list. Each provider package runs it from a test, so `make check`
// (and CI) fails the build. The runtime half is provider.AllowList.Check, called before every
// request.
//
// What it can see: every call to one of the provider's path builders (Builder), with the path
// assembled from string literals, package constants and local variables assigned from them;
// segments known only at run time (IDs) become "{}", which matches only a placeholder in the
// allow-list. A path that is entirely run-time data (a nextLink, url_private, a content URL
// returned by the provider) is not a reference in the source; the runtime guard checks it.
// Every http(s) URL literal outside documentation constants (names starting "Doc"/"doc") and
// OAuth scope identifiers (names containing "Scope") must be on one of the allow-list's origins.
package endpointscan

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/hassaankhalid225/evidence-mesh/internal/provider"
)

// ArgMode says how a builder's arguments form the path.
type ArgMode int

const (
	// Segments: every argument from Arg on is one path segment ("userPath(\"messages\", id)").
	Segments ArgMode = iota
	// Path: argument Arg is the whole path, possibly concatenated, possibly with a query.
	Path
	// Method: argument Arg is a Web API method name; the path is "/" + name.
	Method
)

// Builder is a function or method whose calls build a request path.
type Builder struct {
	Name   string  // the called name, e.g. "userPath" (matches f(...) and x.f(...))
	Origin string  // provider.Origin* the path is relative to
	Prefix string  // template the builder puts before the arguments, e.g. "/users/{mailbox}"
	Mode   ArgMode //
	Arg    int     // index of the first path argument
}

// Ref is one request path the source builds.
type Ref struct {
	Pos      string // file:line
	Builder  string
	Origin   string
	Template string
}

// Result is what Scan found.
type Result struct {
	Refs []Ref
	// Dynamic lists builder calls whose path is entirely run-time data (left to the runtime guard).
	Dynamic []string
	// URLs lists http(s) URL literals outside documentation and scope constants: "file:line url".
	URLs []URLLiteral
}

// URLLiteral is one URL written in the source.
type URLLiteral struct {
	Pos, URL string
}

const dyn = "\x00" // stands for a value known only at run time

// Scan parses the non-test Go files of dir.
func Scan(dir string, builders []Builder) (*Result, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, n), nil, 0)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	consts := packageConsts(files)
	byName := map[string]Builder{}
	for _, b := range builders {
		byName[b.Name] = b
	}
	res := &Result{}
	for _, f := range files {
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Body != nil {
				scanFunc(fset, fd, byName, consts, res)
			}
		}
		res.URLs = append(res.URLs, urlLiterals(fset, f)...)
	}
	sort.Slice(res.Refs, func(i, j int) bool { return res.Refs[i].Pos < res.Refs[j].Pos })
	sort.Strings(res.Dynamic)
	sort.Slice(res.URLs, func(i, j int) bool { return res.URLs[i].Pos < res.URLs[j].Pos })
	return res, nil
}

// Check scans dir and returns one problem per path not on al and per URL literal whose host is
// not the host of one of al's origins, sorted. It also fails when no builder call is found at
// all, so a renamed builder cannot silently turn the check off.
func Check(dir string, al provider.AllowList, builders []Builder) ([]string, error) {
	res, err := Scan(dir, builders)
	if err != nil {
		return nil, err
	}
	var probs []string
	if len(res.Refs) == 0 {
		probs = append(probs, fmt.Sprintf("%s: no request path built with %d builder(s); is the builder list current?", dir, len(builders)))
	}
	for _, r := range res.Refs {
		if !al.Matches(r.Origin, r.Template) {
			probs = append(probs, fmt.Sprintf("%s: %s builds %s (origin %s), which is not on the %s allow-list", r.Pos, r.Builder, r.Template, r.Origin, al.Provider))
		}
	}
	hosts := map[string]bool{}
	for _, o := range al.Origins {
		if u, err := url.Parse(o); err == nil && u.Host != "" {
			hosts[strings.ToLower(u.Host)] = true
		}
	}
	for _, l := range res.URLs {
		u, err := url.Parse(l.URL)
		if err != nil || !hosts[strings.ToLower(u.Host)] {
			probs = append(probs, fmt.Sprintf("%s: URL %q is not on an allow-listed origin of %s", l.Pos, l.URL, al.Provider))
		}
	}
	sort.Strings(probs)
	return probs, nil
}

func packageConsts(files []*ast.File) map[string]ast.Expr {
	out := map[string]ast.Expr{}
	for _, f := range files {
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, s := range gd.Specs {
				vs := s.(*ast.ValueSpec)
				for i, n := range vs.Names {
					if i < len(vs.Values) {
						out[n.Name] = vs.Values[i]
					}
				}
			}
		}
	}
	return out
}

func calledName(c *ast.CallExpr) string {
	switch f := c.Fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		return f.Sel.Name
	}
	return ""
}

func scanFunc(fset *token.FileSet, fd *ast.FuncDecl, builders map[string]Builder, consts map[string]ast.Expr, res *Result) {
	locals := localAssignments(fd)
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		b, ok := builders[calledName(c)]
		if !ok || len(c.Args) <= b.Arg || c.Ellipsis.IsValid() {
			return true
		}
		pos := fset.Position(c.Pos())
		where := fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
		var tpls []string
		switch b.Mode {
		case Segments:
			var segs []string
			for _, a := range c.Args[b.Arg:] {
				v := eval(a, consts)
				if strings.Contains(v, dyn) || v == "" {
					v = "{}"
				}
				segs = append(segs, v)
			}
			tpls = []string{b.Prefix + "/" + strings.Join(segs, "/")}
		case Path, Method:
			for _, v := range candidates(c.Args[b.Arg], consts, locals) {
				if b.Mode == Method {
					if strings.Contains(v, dyn) {
						continue
					}
					tpls = append(tpls, b.Prefix+"/"+v)
					continue
				}
				tpls = append(tpls, b.Prefix+pathTemplate(v))
			}
		}
		if len(tpls) == 0 {
			res.Dynamic = append(res.Dynamic, where+" "+b.Name)
		}
		for _, t := range tpls {
			res.Refs = append(res.Refs, Ref{Pos: where, Builder: b.Name, Origin: b.Origin, Template: t})
		}
		return true
	})
}

// candidates evaluates a path argument. A local variable stands for every value assigned to it in
// the function. Values that are entirely run-time data are dropped.
func candidates(e ast.Expr, consts map[string]ast.Expr, locals map[string][]ast.Expr) []string {
	var exprs []ast.Expr
	if id, ok := e.(*ast.Ident); ok && len(locals[id.Name]) > 0 {
		exprs = locals[id.Name]
	} else {
		exprs = []ast.Expr{e}
	}
	var out []string
	for _, x := range exprs {
		v := eval(x, consts)
		if strings.Trim(v, dyn) == "" {
			continue
		}
		out = append(out, v)
	}
	return out
}

// pathTemplate turns an evaluated path into a template: the query is cut, a segment holding
// run-time data becomes "{}".
func pathTemplate(v string) string {
	if i := strings.IndexByte(v, '?'); i >= 0 {
		v = v[:i]
	}
	segs := strings.Split(v, "/")
	for i, s := range segs {
		if strings.Contains(s, dyn) {
			segs[i] = "{}"
		}
	}
	return strings.Join(segs, "/")
}

// eval renders a string expression: literals and package constants as written, anything else as
// dyn.
func eval(e ast.Expr, consts map[string]ast.Expr) string {
	return evalDepth(e, consts, 0)
}

func evalDepth(e ast.Expr, consts map[string]ast.Expr, depth int) string {
	if depth > 20 {
		return dyn
	}
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			if s, err := strconv.Unquote(x.Value); err == nil {
				return s
			}
		}
	case *ast.ParenExpr:
		return evalDepth(x.X, consts, depth+1)
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			return evalDepth(x.X, consts, depth+1) + evalDepth(x.Y, consts, depth+1)
		}
	case *ast.Ident:
		if v, ok := consts[x.Name]; ok {
			return evalDepth(v, consts, depth+1)
		}
	}
	return dyn
}

// localAssignments maps each local name to the expressions assigned to it in fd (":=" and "=").
func localAssignments(fd *ast.FuncDecl) map[string][]ast.Expr {
	out := map[string][]ast.Expr{}
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != len(as.Rhs) {
			return true
		}
		for i, l := range as.Lhs {
			if id, ok := l.(*ast.Ident); ok {
				out[id.Name] = append(out[id.Name], as.Rhs[i])
			}
		}
		return true
	})
	return out
}

// urlLiterals returns the http(s) URL literals of f, except in constants or variables named as
// documentation ("Doc…", "doc…") or OAuth scope identifiers ("…Scope…"), which are never
// requested. A bare scheme ("https://") is a prefix, not a URL.
func urlLiterals(fset *token.FileSet, f *ast.File) []URLLiteral {
	exempt := map[*ast.BasicLit]bool{}
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, s := range gd.Specs {
			vs, ok := s.(*ast.ValueSpec)
			if !ok {
				continue
			}
			skip := false
			for _, n := range vs.Names {
				if strings.HasPrefix(n.Name, "Doc") || strings.HasPrefix(n.Name, "doc") || strings.Contains(n.Name, "Scope") {
					skip = true
				}
			}
			if !skip {
				continue
			}
			for _, v := range vs.Values {
				ast.Inspect(v, func(n ast.Node) bool {
					if bl, ok := n.(*ast.BasicLit); ok {
						exempt[bl] = true
					}
					return true
				})
			}
		}
	}
	var out []URLLiteral
	ast.Inspect(f, func(n ast.Node) bool {
		bl, ok := n.(*ast.BasicLit)
		if !ok || bl.Kind != token.STRING || exempt[bl] {
			return true
		}
		s, err := strconv.Unquote(bl.Value)
		if err != nil {
			return true
		}
		ls := strings.ToLower(s)
		if (!strings.HasPrefix(ls, "http://") && !strings.HasPrefix(ls, "https://")) || ls == "http://" || ls == "https://" {
			return true
		}
		pos := fset.Position(bl.Pos())
		out = append(out, URLLiteral{Pos: fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line), URL: s})
		return true
	})
	return out
}
