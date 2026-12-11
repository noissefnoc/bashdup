// Package astnorm deterministically serializes and hashes shell AST subtrees
// in strict (Type-1) or normalized (Type-2 alpha-renaming) modes.
package astnorm

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Mode controls AST normalization behavior.
type Mode string

const (
	ModeStrict     Mode = "strict"
	ModeNormalized Mode = "normalized"
)

// ParseMode validates and returns a Mode.
func ParseMode(s string) (Mode, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "strict":
		return ModeStrict, nil
	case "normalized":
		return ModeNormalized, nil
	default:
		return "", fmt.Errorf("unsupported mode %q (supported: strict, normalized)", s)
	}
}

// Result contains the deterministic serialization, SHA-256 digest, and AST metrics.
type Result struct {
	Hash      [32]byte
	Canonical string
	NodeCount int
	StmtCount int
}

// NormalizeFunc serializes a function body (plus any redirects attached to the FuncDecl statement).
// Function name and RsrvWord/Parens syntax variations are intentionally omitted so that
// `foo() { ... }` and `function bar { ... }` produce identical hashes when their bodies match.
func NormalizeFunc(decl *syntax.FuncDecl, redirs []*syntax.Redirect, mode Mode) Result {
	w := newSerializer(mode)
	w.write("(func-body ")
	if decl != nil && decl.Body != nil {
		w.stmt(decl.Body)
	}
	if len(redirs) > 0 {
		w.write(" (redirs")
		for _, r := range redirs {
			w.write(" ")
			w.redirect(r)
		}
		w.write(")")
	}
	w.write(")")
	return w.finish()
}

// NormalizeStmts serializes a contiguous slice of statements within a single normalization scope.
func NormalizeStmts(stmts []*syntax.Stmt, mode Mode) Result {
	w := newSerializer(mode)
	w.write("(stmts")
	for _, s := range stmts {
		w.write(" ")
		w.stmt(s)
	}
	w.write(")")
	return w.finish()
}

// NormalizeStmt serializes a single statement within its own normalization scope.
func NormalizeStmt(s *syntax.Stmt, mode Mode) Result {
	return NormalizeStmts([]*syntax.Stmt{s}, mode)
}

var preservedVars = map[string]bool{
	"@": true, "*": true, "#": true, "?": true, "-": true, "$": true, "!": true, "_": true,
	"IFS": true, "PATH": true, "HOME": true, "PWD": true, "OLDPWD": true, "USER": true,
	"SHELL": true, "LINENO": true, "FUNCNAME": true, "BASH_SOURCE": true, "BASH_LINENO": true,
	"PIPESTATUS": true, "OPTIND": true, "OPTARG": true, "REPLY": true, "SECONDS": true,
	"RANDOM": true, "SHLVL": true, "UID": true, "EUID": true, "GROUPS": true,
	"HOSTNAME": true, "OSTYPE": true, "MACHTYPE": true, "TMPDIR": true, "TERM": true,
}

func isPreservedVar(name string) bool {
	if preservedVars[name] {
		return true
	}
	// Positional parameters: $0, $1, $2, ...
	if name == "" {
		return true
	}
	for i := 0; i < len(name); i++ {
		if name[i] < '0' || name[i] > '9' {
			return false
		}
	}
	return true
}

type wordRole uint8

const (
	roleData wordRole = iota
	roleCmdName
	roleCmdArg
	roleTestArg // arguments to `[` or `test`
	roleArithm
)

type serializer struct {
	mode      Mode
	buf       strings.Builder
	vars      map[string]string
	lits      map[string]string
	nodeCount int
	stmtCount int
}

func newSerializer(mode Mode) *serializer {
	return &serializer{
		mode: mode,
		vars: make(map[string]string),
		lits: make(map[string]string),
	}
}

func (s *serializer) finish() Result {
	canon := s.buf.String()
	return Result{
		Hash:      sha256.Sum256([]byte(canon)),
		Canonical: canon,
		NodeCount: s.nodeCount,
		StmtCount: s.stmtCount,
	}
}

func (s *serializer) write(str string) {
	s.buf.WriteString(str)
}

func (s *serializer) writeQuoted(str string) {
	s.buf.WriteString(strconv.Quote(str))
}

func (s *serializer) mapVar(name string) string {
	if s.mode != ModeNormalized || isPreservedVar(name) {
		return name
	}
	if mapped, ok := s.vars[name]; ok {
		return mapped
	}
	mapped := fmt.Sprintf("$V%d", len(s.vars))
	s.vars[name] = mapped
	return mapped
}

func (s *serializer) mapLit(val string) string {
	if s.mode != ModeNormalized {
		return val
	}
	if mapped, ok := s.lits[val]; ok {
		return mapped
	}
	mapped := fmt.Sprintf("$S%d", len(s.lits))
	s.lits[val] = mapped
	return mapped
}

func (s *serializer) stmt(st *syntax.Stmt) {
	if st == nil {
		s.write("nil")
		return
	}
	s.nodeCount++
	s.stmtCount++
	s.write("(stmt")
	if st.Negated {
		s.write(" !")
	}
	if st.Background {
		s.write(" &")
	}
	if st.Coprocess {
		s.write(" |&")
	}
	if st.Disown {
		s.write(" &|")
	}
	if st.Cmd != nil {
		s.write(" ")
		s.command(st.Cmd)
	}
	if len(st.Redirs) > 0 {
		s.write(" (redirs")
		for _, r := range st.Redirs {
			s.write(" ")
			s.redirect(r)
		}
		s.write(")")
	}
	s.write(")")
}

func (s *serializer) stmts(list []*syntax.Stmt) {
	s.write("(")
	for i, st := range list {
		if i > 0 {
			s.write(" ")
		}
		s.stmt(st)
	}
	s.write(")")
}

func (s *serializer) command(cmd syntax.Command) {
	if cmd == nil {
		s.write("nil")
		return
	}
	s.nodeCount++
	switch c := cmd.(type) {
	case *syntax.CallExpr:
		s.write("(call")
		if len(c.Assigns) > 0 {
			s.write(" (assigns")
			for _, a := range c.Assigns {
				s.write(" ")
				s.assign(a)
			}
			s.write(")")
		}
		if len(c.Args) > 0 {
			isTestCmd := isSingleLit(c.Args[0], "[") || isSingleLit(c.Args[0], "test")
			s.write(" (args")
			for i, arg := range c.Args {
				s.write(" ")
				role := roleCmdArg
				if i == 0 {
					role = roleCmdName
				} else if isTestCmd {
					role = roleTestArg
				}
				s.word(arg, role)
			}
			s.write(")")
		}
		s.write(")")

	case *syntax.IfClause:
		s.write("(if ")
		s.stmts(c.Cond)
		s.write(" ")
		s.stmts(c.Then)
		if c.Else != nil {
			s.write(" ")
			s.command(c.Else)
		}
		s.write(")")

	case *syntax.WhileClause:
		if c.Until {
			s.write("(until ")
		} else {
			s.write("(while ")
		}
		s.stmts(c.Cond)
		s.write(" ")
		s.stmts(c.Do)
		s.write(")")

	case *syntax.ForClause:
		if c.Select {
			s.write("(select ")
		} else {
			s.write("(for ")
		}
		s.loop(c.Loop)
		s.write(" ")
		s.stmts(c.Do)
		s.write(")")

	case *syntax.CaseClause:
		s.write("(case ")
		s.word(c.Word, roleData)
		for _, item := range c.Items {
			s.nodeCount++
			s.write(" (item ")
			s.write(item.Op.String())
			s.write(" (pats")
			for _, p := range item.Patterns {
				s.write(" ")
				s.word(p, roleCmdArg)
			}
			s.write(") ")
			s.stmts(item.Stmts)
			s.write(")")
		}
		s.write(")")

	case *syntax.Block:
		s.write("(block ")
		s.stmts(c.Stmts)
		s.write(")")

	case *syntax.Subshell:
		s.write("(subshell ")
		s.stmts(c.Stmts)
		s.write(")")

	case *syntax.BinaryCmd:
		s.write("(bin ")
		s.write(c.Op.String())
		s.write(" ")
		s.stmt(c.X)
		s.write(" ")
		s.stmt(c.Y)
		s.write(")")

	case *syntax.FuncDecl:
		s.write("(func ")
		if c.Name != nil {
			s.writeQuoted(s.mapVar(c.Name.Value))
		} else if len(c.Names) > 0 {
			s.write("(")
			for i, nm := range c.Names {
				if i > 0 {
					s.write(" ")
				}
				s.writeQuoted(s.mapVar(nm.Value))
			}
			s.write(")")
		} else {
			s.write("anon")
		}
		s.write(" ")
		s.stmt(c.Body)
		if len(c.Args) > 0 {
			s.write(" (args")
			for _, a := range c.Args {
				s.write(" ")
				s.word(a, roleData)
			}
			s.write(")")
		}
		s.write(")")

	case *syntax.ArithmCmd:
		s.write("(arithm-cmd")
		if c.Unsigned {
			s.write(" unsigned")
		}
		s.write(" ")
		s.arithmExpr(c.X)
		s.write(")")

	case *syntax.TestClause:
		s.write("(test ")
		s.testExpr(c.X)
		s.write(")")

	case *syntax.DeclClause:
		s.write("(decl ")
		if c.Variant != nil {
			s.writeQuoted(c.Variant.Value)
		}
		if len(c.Assigns) > 0 {
			s.write(" (prefix")
			for _, a := range c.Assigns {
				s.write(" ")
				s.assign(a)
			}
			s.write(")")
		}
		for _, a := range c.Args {
			s.write(" ")
			s.declAssign(a)
		}
		s.write(")")

	case *syntax.LetClause:
		s.write("(let")
		for _, e := range c.Exprs {
			s.write(" ")
			s.arithmExpr(e)
		}
		s.write(")")

	case *syntax.TimeClause:
		s.write("(time")
		if c.PosixFormat {
			s.write(" -p")
		}
		if c.Stmt != nil {
			s.write(" ")
			s.stmt(c.Stmt)
		}
		s.write(")")

	case *syntax.CoprocClause:
		s.write("(coproc")
		if c.Name != nil {
			s.write(" ")
			s.word(c.Name, roleData)
		}
		if c.Stmt != nil {
			s.write(" ")
			s.stmt(c.Stmt)
		}
		s.write(")")

	case *syntax.TestDecl:
		s.write("(bats-test ")
		s.word(c.Description, roleData)
		s.write(" ")
		s.stmt(c.Body)
		s.write(")")

	default:
		s.write(fmt.Sprintf("(cmd:%T)", c))
	}
}

func (s *serializer) loop(lp syntax.Loop) {
	if lp == nil {
		s.write("nil")
		return
	}
	s.nodeCount++
	switch l := lp.(type) {
	case *syntax.WordIter:
		s.write("(word-iter ")
		if l.Name != nil {
			s.writeQuoted(s.mapVar(l.Name.Value))
		}
		if l.InPos.IsValid() {
			s.write(" in")
		}
		for _, item := range l.Items {
			s.write(" ")
			s.word(item, roleData)
		}
		s.write(")")

	case *syntax.CStyleLoop:
		s.write("(c-loop ")
		s.arithmExpr(l.Init)
		s.write(" ")
		s.arithmExpr(l.Cond)
		s.write(" ")
		s.arithmExpr(l.Post)
		s.write(")")

	default:
		s.write(fmt.Sprintf("(loop:%T)", l))
	}
}

func (s *serializer) assign(a *syntax.Assign) {
	if a == nil {
		s.write("nil")
		return
	}
	s.nodeCount++
	s.write("(assign")
	if a.Append {
		s.write(" +=")
	} else if a.Naked {
		s.write(" naked")
	}
	if a.Name != nil {
		s.write(" ")
		s.writeQuoted(s.mapVar(a.Name.Value))
	}
	if a.Index != nil {
		s.write(" [")
		s.arithmExpr(a.Index)
		s.write("]")
	}
	if a.Value != nil {
		s.write(" ")
		s.word(a.Value, roleData)
	}
	if a.Array != nil {
		s.nodeCount++
		s.write(" (array")
		for _, el := range a.Array.Elems {
			s.nodeCount++
			s.write(" (elem")
			if el.Index != nil {
				s.write(" [")
				s.arithmExpr(el.Index)
				s.write("]")
			}
			if el.Value != nil {
				s.write(" ")
				s.word(el.Value, roleData)
			}
			s.write(")")
		}
		s.write(")")
	}
	s.write(")")
}

func (s *serializer) declAssign(a *syntax.Assign) {
	if a == nil {
		s.write("nil")
		return
	}
	// Naked options in declare/local/export (e.g. `local -r`, `declare -a`) have Name==nil and Value set.
	if a.Naked && a.Name == nil && a.Value != nil {
		s.nodeCount++
		s.write("(decl-arg ")
		s.word(a.Value, roleCmdArg)
		s.write(")")
		return
	}
	s.assign(a)
}

func (s *serializer) redirect(r *syntax.Redirect) {
	if r == nil {
		s.write("nil")
		return
	}
	s.nodeCount++
	s.write("(redir ")
	if r.N != nil {
		// Preserve numeric file descriptors; alpha-rename {varname}>var FDs.
		if isPreservedVar(r.N.Value) {
			s.writeQuoted(r.N.Value)
		} else {
			s.writeQuoted(s.mapVar(r.N.Value))
		}
		s.write(" ")
	}
	s.write(r.Op.String())
	if r.Word != nil {
		s.write(" ")
		s.word(r.Word, roleData)
	}
	if r.Hdoc != nil {
		s.write(" (hdoc ")
		s.word(r.Hdoc, roleData)
		s.write(")")
	}
	s.write(")")
}

func (s *serializer) word(w *syntax.Word, role wordRole) {
	if w == nil {
		s.write("nil")
		return
	}
	s.nodeCount++

	// Fast path for single-part literals with role-specific preservation rules in normalized mode.
	if len(w.Parts) == 1 {
		if lit, ok := w.Parts[0].(*syntax.Lit); ok {
			s.nodeCount++
			s.writeSingleLit(lit.Value, role)
			return
		}
	}

	s.write("(w")
	for i, part := range w.Parts {
		s.write(" ")
		partRole := roleData
		if role == roleCmdName && i == 0 {
			partRole = roleCmdName
		} else if role == roleCmdArg && i == 0 {
			// Preserve flag prefix in forms like `--flag="$val"`.
			if lit, ok := part.(*syntax.Lit); ok && strings.HasPrefix(lit.Value, "-") && strings.HasSuffix(lit.Value, "=") {
				partRole = roleCmdName
			}
		}
		s.wordPart(part, partRole)
	}
	s.write(")")
}

func (s *serializer) writeSingleLit(val string, role wordRole) {
	if s.mode != ModeNormalized {
		s.write("(lit ")
		s.writeQuoted(val)
		s.write(")")
		return
	}

	switch role {
	case roleCmdName:
		s.write("(cmd ")
		s.writeQuoted(val)
		s.write(")")
	case roleCmdArg:
		if strings.HasPrefix(val, "-") && len(val) > 1 {
			if eq := strings.IndexByte(val, '='); eq > 1 {
				// Preserve `--flag=` and normalize value part.
				s.write("(flag-kv ")
				s.writeQuoted(val[:eq+1])
				s.write(" ")
				s.writeQuoted(s.mapLit(val[eq+1:]))
				s.write(")")
				return
			}
			s.write("(flag ")
			s.writeQuoted(val)
			s.write(")")
			return
		}
		s.write("(lit ")
		s.writeQuoted(s.mapLit(val))
		s.write(")")
	case roleTestArg:
		if isTestOperatorToken(val) {
			s.write("(op ")
			s.writeQuoted(val)
			s.write(")")
			return
		}
		s.write("(lit ")
		s.writeQuoted(s.mapLit(val))
		s.write(")")
	case roleArithm:
		if syntax.ValidName(val) {
			s.write("(avar ")
			s.writeQuoted(s.mapVar(val))
			s.write(")")
			return
		}
		s.write("(alit ")
		s.writeQuoted(s.mapLit(val))
		s.write(")")
	default:
		s.write("(lit ")
		s.writeQuoted(s.mapLit(val))
		s.write(")")
	}
}

func (s *serializer) wordPart(p syntax.WordPart, role wordRole) {
	if p == nil {
		s.write("nil")
		return
	}
	s.nodeCount++
	switch pt := p.(type) {
	case *syntax.Lit:
		if role == roleCmdName {
			s.write("(cmd ")
			s.writeQuoted(pt.Value)
			s.write(")")
		} else {
			s.write("(lit ")
			s.writeQuoted(s.mapLit(pt.Value))
			s.write(")")
		}

	case *syntax.SglQuoted:
		s.write("(sq")
		if pt.Dollar {
			s.write(" $")
		}
		s.write(" ")
		s.writeQuoted(s.mapLit(pt.Value))
		s.write(")")

	case *syntax.DblQuoted:
		s.write("(dq")
		if pt.Dollar {
			s.write(" $")
		}
		for _, sub := range pt.Parts {
			s.write(" ")
			s.wordPart(sub, roleData)
		}
		s.write(")")

	case *syntax.ParamExp:
		s.paramExp(pt)

	case *syntax.CmdSubst:
		s.write("(cmdsubst")
		if pt.TempFile {
			s.write(" temp")
		}
		if pt.ReplyVar {
			s.write(" reply")
		}
		s.write(" ")
		s.stmts(pt.Stmts)
		s.write(")")

	case *syntax.ArithmExp:
		s.write("(aexp")
		if pt.Unsigned {
			s.write(" unsigned")
		}
		s.write(" ")
		s.arithmExpr(pt.X)
		s.write(")")

	case *syntax.ProcSubst:
		s.write("(procsubst ")
		s.write(pt.Op.String())
		s.write(" ")
		s.stmts(pt.Stmts)
		s.write(")")

	case *syntax.ExtGlob:
		s.write("(extglob ")
		s.write(pt.Op.String())
		s.write(" ")
		if pt.Pattern != nil {
			s.writeQuoted(s.mapLit(pt.Pattern.Value))
		}
		s.write(")")

	case *syntax.BraceExp:
		s.write("(brace")
		if pt.Sequence {
			s.write(" seq")
		}
		for _, el := range pt.Elems {
			s.write(" ")
			s.word(el, roleData)
		}
		s.write(")")

	default:
		s.write(fmt.Sprintf("(wp:%T)", pt))
	}
}

func (s *serializer) paramExp(pe *syntax.ParamExp) {
	s.write("(param")
	if pe.Excl {
		s.write(" !")
	}
	if pe.Length {
		s.write(" #")
	}
	if pe.Width {
		s.write(" %")
	}
	if pe.IsSet {
		s.write(" +")
	}
	if pe.Flags != nil {
		s.write(" flags:")
		s.writeQuoted(pe.Flags.Value)
	}
	if pe.Param != nil {
		s.write(" ")
		s.writeQuoted(s.mapVar(pe.Param.Value))
	}
	if pe.NestedParam != nil {
		s.write(" ")
		s.wordPart(pe.NestedParam, roleData)
	}
	if pe.Index != nil {
		s.write(" [")
		s.arithmExpr(pe.Index)
		s.write("]")
	}
	for _, sub := range pe.Subscripts {
		s.write(" [")
		s.arithmExpr(sub)
		s.write("]")
	}
	if pe.Slice != nil {
		s.nodeCount++
		s.write(" (slice ")
		s.arithmExpr(pe.Slice.Offset)
		s.write(" ")
		s.arithmExpr(pe.Slice.Length)
		s.write(")")
	}
	if pe.Repl != nil {
		s.nodeCount++
		s.write(" (repl")
		if pe.Repl.All {
			s.write(" all")
		}
		s.write(" ")
		s.word(pe.Repl.Orig, roleData)
		s.write(" ")
		s.word(pe.Repl.With, roleData)
		s.write(")")
	}
	if pe.Names != 0 {
		s.write(" names:")
		s.write(pe.Names.String())
	}
	if pe.Exp != nil {
		s.nodeCount++
		s.write(" (exp ")
		s.write(pe.Exp.Op.String())
		s.write(" ")
		s.word(pe.Exp.Word, roleData)
		s.write(")")
	}
	s.write(")")
}

func (s *serializer) arithmExpr(expr syntax.ArithmExpr) {
	if expr == nil {
		s.write("nil")
		return
	}
	s.nodeCount++
	switch e := expr.(type) {
	case *syntax.BinaryArithm:
		s.write("(abin ")
		s.write(e.Op.String())
		s.write(" ")
		s.arithmExpr(e.X)
		s.write(" ")
		s.arithmExpr(e.Y)
		s.write(")")
	case *syntax.UnaryArithm:
		s.write("(aun ")
		s.write(e.Op.String())
		if e.Post {
			s.write(" post")
		}
		s.write(" ")
		s.arithmExpr(e.X)
		s.write(")")
	case *syntax.ParenArithm:
		s.write("(aparen ")
		s.arithmExpr(e.X)
		s.write(")")
	case *syntax.Word:
		s.word(e, roleArithm)
	default:
		s.write(fmt.Sprintf("(arithm:%T)", e))
	}
}

func (s *serializer) testExpr(expr syntax.TestExpr) {
	if expr == nil {
		s.write("nil")
		return
	}
	s.nodeCount++
	switch e := expr.(type) {
	case *syntax.BinaryTest:
		s.write("(tbin ")
		s.write(e.Op.String())
		s.write(" ")
		s.testExpr(e.X)
		s.write(" ")
		s.testExpr(e.Y)
		s.write(")")
	case *syntax.UnaryTest:
		s.write("(tun ")
		s.write(e.Op.String())
		s.write(" ")
		s.testExpr(e.X)
		s.write(")")
	case *syntax.ParenTest:
		s.write("(tparen ")
		s.testExpr(e.X)
		s.write(")")
	case *syntax.Word:
		s.word(e, roleData)
	default:
		s.write(fmt.Sprintf("(test:%T)", e))
	}
}

func isSingleLit(w *syntax.Word, want string) bool {
	if w == nil || len(w.Parts) != 1 {
		return false
	}
	lit, ok := w.Parts[0].(*syntax.Lit)
	return ok && lit.Value == want
}

func isTestOperatorToken(val string) bool {
	if strings.HasPrefix(val, "-") && len(val) > 1 {
		return true
	}
	switch val {
	case "]", "=", "==", "!=", "<", ">", "!", "(", ")":
		return true
	default:
		return false
	}
}
