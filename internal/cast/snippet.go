package cast

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/evanw/esbuild/pkg/api"
)

// The snippet miner, see docs/castwork.md "P3". Code an agent runs again
// and again with other values becomes a candidate: the literals that
// differ between runs turn into parameters, and the candidate must give
// the same result as every run it came from, replayed against the calls
// those runs logged. A person approves it before code can call it with
// cast.run.

// MinRuns is how many completed runs of the same code shape make a
// candidate.
const MinRuns = 3

// literal is a string or number in normalized code.
type literal struct {
	start, end int
	kind       byte // 'S' string, 'N' number
	key        string
}

// shaped is code in a normal form: transpiled, minified, its literals
// found. Shape hides the literals, so runs that differ only in values
// share it.
type shaped struct {
	fn    string // the function expression, minified JavaScript
	lits  []literal
	shape string
}

// normalize puts the code of a run in normal form. Only code that takes
// no parameters, as codemode runs it, can become a snippet.
func normalize(code string) (shaped, error) {
	r := api.Transform("const __main = ("+code+"\n);", api.TransformOptions{Loader: api.LoaderTS, Target: api.ES2020, MinifyWhitespace: true})
	if len(r.Errors) > 0 {
		return shaped{}, errors.New("code does not compile")
	}
	js := strings.TrimSpace(string(r.Code))
	fn, ok := strings.CutPrefix(js, "const __main=")
	if !ok {
		return shaped{}, errors.New("unexpected form")
	}
	fn = strings.TrimSuffix(fn, ";")
	if inner, ok := strings.CutPrefix(fn, "("); ok && strings.HasSuffix(inner, ")") {
		fn = strings.TrimSuffix(inner, ")")
	}
	if !strings.HasPrefix(fn, "async()=>") && !strings.HasPrefix(fn, "()=>") {
		return shaped{}, errors.New("not a function of no parameters")
	}
	lits, err := literals(fn)
	if err != nil {
		return shaped{}, err
	}
	var b strings.Builder
	at := 0
	for _, l := range lits {
		b.WriteString(fn[at:l.start])
		b.WriteString("\x00")
		b.WriteByte(l.kind)
		at = l.end
	}
	b.WriteString(fn[at:])
	sum := sha256.Sum256([]byte(b.String()))
	return shaped{fn: fn, lits: lits, shape: hex.EncodeToString(sum[:])}, nil
}

var regexBefore = map[string]bool{"return": true, "typeof": true, "case": true, "do": true, "else": true, "in": true, "of": true,
	"new": true, "delete": true, "void": true, "throw": true, "instanceof": true, "yield": true, "await": true}

// literals finds the string and number literals of minified JavaScript.
// Template literals without substitutions count as strings; those with
// substitutions, and regular expressions, are kept as they are.
func literals(js string) ([]literal, error) {
	var out []literal
	last := ""
	ident := func(c byte) bool {
		return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
	}
	for i := 0; i < len(js); {
		c := js[i]
		switch {
		case c == '"' || c == '\'' || c == '`':
			j := i + 1
			subst := false
			for ; j < len(js) && js[j] != c; j++ {
				if js[j] == '\\' {
					j++
				} else if c == '`' && js[j] == '$' && j+1 < len(js) && js[j+1] == '{' {
					subst = true
					depth := 0
					for ; j < len(js); j++ {
						if js[j] == '{' {
							depth++
						} else if js[j] == '}' {
							if depth--; depth == 0 {
								break
							}
						}
					}
				}
			}
			if j >= len(js) {
				return nil, errors.New("unterminated string")
			}
			if !subst {
				out = append(out, literal{start: i, end: j + 1, kind: 'S', key: keyBefore(js, i)})
			}
			i, last = j+1, "lit"
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(js) && js[i+1] >= '0' && js[i+1] <= '9':
			j := i
			for j < len(js) && (ident(js[j]) || js[j] == '.' || (js[j] == '+' || js[j] == '-') && (js[j-1] == 'e' || js[j-1] == 'E') && !strings.HasPrefix(strings.ToLower(js[i:j]), "0x")) {
				j++
			}
			out = append(out, literal{start: i, end: j, kind: 'N', key: keyBefore(js, i)})
			i, last = j, "lit"
		case ident(c):
			j := i
			for j < len(js) && ident(js[j]) {
				j++
			}
			i, last = j, js[i:j]
		case c == '/' && (last == "" || len(last) == 1 && strings.ContainsAny(last, "(,=:[!&|?{};+-*%<>~^") || regexBefore[last]):
			j := i + 1
			class := false
			for ; j < len(js); j++ {
				if js[j] == '\\' {
					j++
				} else if js[j] == '[' {
					class = true
				} else if js[j] == ']' {
					class = false
				} else if js[j] == '/' && !class {
					break
				}
			}
			j++
			for j < len(js) && ident(js[j]) {
				j++
			}
			i, last = j, "lit"
		default:
			i, last = i+1, string(c)
		}
	}
	return out, nil
}

var keyName = regexp.MustCompile(`([A-Za-z_$][A-Za-z0-9_$]*)[:=]$`)

// keyBefore names a literal after the property or variable it is given
// to, as path in {path:"a.json"} or name in name="x".
func keyBefore(js string, at int) string {
	m := keyName.FindStringSubmatch(js[max(0, at-40):at])
	if m == nil || regexBefore[m[1]] {
		return ""
	}
	return m[1]
}

// Param is an input of a snippet.
type Param struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Examples []string `json:"examples"`
}

// Snippet is code mined from repeated runs.
type Snippet struct {
	ID          string    `json:"id"`
	Name        string    `json:"name,omitempty"`
	Status      string    `json:"status"` // candidate, approved, rejected, failed
	Description string    `json:"description,omitempty"`
	Params      []Param   `json:"params"`
	Tools       []string  `json:"tools"`
	Code        string    `json:"code"`
	Members     []string  `json:"members"`
	Tests       []Test    `json:"tests"`
	Created     time.Time `json:"created"`
	shape       string
	fn          string
}

// Test is the replay of one run the snippet came from.
type Test struct {
	Execution string `json:"executionId"`
	Passed    bool   `json:"passed"`
	Error     string `json:"error,omitempty"`
}

// Declaration is how code calls the snippet.
func (s Snippet) Declaration() string {
	var fields []string
	for _, p := range s.Params {
		fields = append(fields, fmt.Sprintf("%s: %s", p.Name, p.Type))
	}
	in := "{}"
	if len(fields) > 0 {
		in = "{ " + strings.Join(fields, "; ") + " }"
	}
	d := ""
	if s.Description != "" {
		d = "/** " + s.Description + " */\n"
	}
	return fmt.Sprintf("%scast.run(%q, input: %s): Promise<unknown>", d, s.Name, in)
}

// parameterize makes a snippet of runs that share a shape: literals that
// differ become fields of the input, __in.
func parameterize(runs []shaped) (fn string, params []Param, values [][]string) {
	first := runs[0]
	names := map[string]bool{}
	var b strings.Builder
	at := 0
	values = make([][]string, len(runs))
	for i, l := range first.lits {
		same := true
		for _, r := range runs[1:] {
			same = same && r.fn[r.lits[i].start:r.lits[i].end] == first.fn[l.start:l.end]
		}
		if same {
			continue
		}
		name := l.key
		if name == "" || name == "__in" {
			name = "value"
		}
		for n := 2; names[name]; n++ {
			name = fmt.Sprintf("%s%d", strings.TrimRight(name, "0123456789"), n)
		}
		names[name] = true
		p := Param{Name: name, Type: map[byte]string{'S': "string", 'N': "number"}[l.kind]}
		for k, r := range runs {
			text := r.fn[r.lits[i].start:r.lits[i].end]
			values[k] = append(values[k], name+":"+text)
			if len(p.Examples) < 3 {
				p.Examples = append(p.Examples, text)
			}
		}
		params = append(params, p)
		b.WriteString(first.fn[at:l.start])
		b.WriteString("__in." + name)
		at = l.end
	}
	b.WriteString(first.fn[at:])
	fn = b.String()
	if rest, ok := strings.CutPrefix(fn, "async()=>"); ok {
		fn = "async(__in)=>" + rest
	} else {
		fn = "(__in)=>" + strings.TrimPrefix(fn, "()=>")
	}
	return fn, params, values
}

// pretty formats minified code for a person to read.
func pretty(fn string) string {
	r := api.Transform("const snippet = "+fn+";", api.TransformOptions{Loader: api.LoaderJS})
	if len(r.Errors) > 0 {
		return fn
	}
	return strings.TrimSpace(string(r.Code))
}

// Mine makes candidates of the code shapes that ran MinRuns times or more
// and have none yet, and tests each against its runs.
func (c *Castwork) Mine(ctx context.Context) ([]Snippet, error) {
	if c.Store == nil {
		return nil, errors.New("no execution log to mine")
	}
	shapes, err := c.Store.repeated()
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(shapes))
	for k := range shapes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []Snippet
	for _, k := range keys {
		s, err := c.mine(ctx, shapes[k])
		if err != nil {
			return out, err
		}
		if s != nil {
			out = append(out, *s)
		}
	}
	return out, nil
}

// mineShape mines one shape, as a run that has it completes.
func (c *Castwork) mineShape(ctx context.Context, shape string) (*Snippet, error) {
	shapes, err := c.Store.repeated()
	if err != nil || shapes[shape] == nil {
		return nil, err
	}
	return c.mine(ctx, shapes[shape])
}

func (c *Castwork) mine(ctx context.Context, ids []string) (*Snippet, error) {
	if len(ids) > 10 {
		ids = ids[:10] // the latest runs are enough to test against
	}
	var runs []shaped
	var execs []Execution
	for _, id := range ids {
		e, err := c.Store.Execution(id)
		if err != nil {
			return nil, err
		}
		s, err := normalize(e.Code)
		if err != nil {
			continue
		}
		if len(runs) > 0 && (s.shape != runs[0].shape || len(s.lits) != len(runs[0].lits)) {
			continue
		}
		runs, execs = append(runs, s), append(execs, e)
	}
	if len(runs) < MinRuns {
		return nil, nil
	}
	fn, params, values := parameterize(runs)
	s := &Snippet{Status: "candidate", Params: params, Code: pretty(fn), Created: time.Now().UTC(), shape: runs[0].shape, fn: fn}
	id := sha256.Sum256([]byte(runs[0].shape))
	s.ID = hex.EncodeToString(id[:])[:12]
	seen := map[string]bool{}
	for k, e := range execs {
		s.Members = append(s.Members, e.ID)
		for _, call := range e.Calls {
			if t := call.Connector + "." + call.Method; call.Connector != "cast" && !seen[t] {
				seen[t] = true
				s.Tools = append(s.Tools, t)
			}
		}
		t := Test{Execution: e.ID}
		if err := c.replayTest(ctx, fn, "{"+strings.Join(values[k], ",")+"}", e); err != nil {
			t.Error = err.Error()
		} else {
			t.Passed = true
		}
		s.Tests = append(s.Tests, t)
		if !t.Passed {
			s.Status = "failed"
		}
	}
	sort.Strings(s.Tools)
	s.Description = "Calls " + strings.Join(s.Tools, ", ")
	if err := c.Store.addSnippet(*s); err != nil {
		return nil, err
	}
	return s, nil
}

// replayTest runs the snippet with the values of one run, its tools
// answered from that run's log, and compares the result with the run's.
func (c *Castwork) replayTest(ctx context.Context, fn, input string, e Execution) error {
	want, err := c.Store.Result(e.ID)
	if err != nil {
		return err
	}
	r := &run{c: c, id: e.ID, replay: e.Calls, test: true}
	got, err := c.Executor.Run(ctx, "async () => ("+fn+")("+input+")", r, c.Limits)
	if err != nil {
		return err
	}
	if len(r.calls) != len(e.Calls) {
		return fmt.Errorf("made %d of the run's %d calls", len(r.calls), len(e.Calls))
	}
	if !sameJSON(want, []byte(got)) {
		return fmt.Errorf("result differs: %s, the run returned %s", cut(got, 200), cut(string(want), 200))
	}
	return nil
}

var snippetName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

// snippet is what cast.run asks for: the code of an approved snippet,
// once its input has the parameters it declares.
func (c *Castwork) snippet(arg string) (string, error) {
	var a struct {
		Name  string         `json:"name"`
		Input map[string]any `json:"input"`
	}
	if err := json.Unmarshal([]byte(arg), &a); err != nil {
		return "", errors.New("cast.run takes a snippet name and an input object")
	}
	if c.Store == nil {
		return "", errors.New("no snippets without an execution log")
	}
	s, err := c.Store.Snippet(a.Name)
	if err != nil {
		return "", err
	}
	if s.Status != "approved" {
		return "", fmt.Errorf("snippet %s is %s, not approved", a.Name, s.Status)
	}
	for _, p := range s.Params {
		v, ok := a.Input[p.Name]
		_, str := v.(string)
		_, num := v.(float64)
		if !ok || p.Type == "string" && !str || p.Type == "number" && !num {
			return "", fmt.Errorf("cast.run(%q) needs input.%s, a %s; see cast.describe(\"snippet.%s\")", a.Name, p.Name, p.Type, a.Name)
		}
	}
	return s.fn, nil
}

// snippets lists the approved snippets, for cast.search and cast.describe.
func (c *Castwork) snippets() []Snippet {
	if c.Store == nil {
		return nil
	}
	all, err := c.Store.Snippets()
	if err != nil {
		return nil
	}
	var out []Snippet
	for _, s := range all {
		if s.Status == "approved" {
			out = append(out, s)
		}
	}
	return out
}

// ApproveSnippet names a candidate whose tests passed and lets code call it.
func (s *Store) ApproveSnippet(id, name, description string) error {
	if !snippetName.MatchString(name) {
		return fmt.Errorf("a snippet name is lower case letters, digits, - and _: %q", name)
	}
	sn, err := s.Snippet(id)
	if err != nil {
		return err
	}
	if sn.Status != "candidate" {
		return fmt.Errorf("snippet %s is %s: only a candidate whose tests passed can be approved", id, sn.Status)
	}
	if description == "" {
		description = sn.Description
	}
	_, err = s.db.Exec(`UPDATE snippets SET status = 'approved', name = ?, description = ?, decided = ? WHERE id = ?`, name, description, time.Now().UTC().Format(time.RFC3339Nano), sn.ID)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return fmt.Errorf("a snippet is already named %s", name)
	}
	return err
}

// RejectSnippet drops a candidate or an approved snippet. Its shape stays
// known, so the same code is not proposed again.
func (s *Store) RejectSnippet(id string) error {
	sn, err := s.Snippet(id)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE snippets SET status = 'rejected', name = NULL, decided = ? WHERE id = ?`, time.Now().UTC().Format(time.RFC3339Nano), sn.ID)
	return err
}

func (s *Store) addSnippet(sn Snippet) error {
	params, _ := json.Marshal(sn.Params)
	tools, _ := json.Marshal(sn.Tools)
	members, _ := json.Marshal(sn.Members)
	tests, _ := json.Marshal(sn.Tests)
	_, err := s.db.Exec(`INSERT INTO snippets (id, shape, status, description, params, tools, code, fn, members, tests, created) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sn.ID, sn.shape, sn.Status, sn.Description, string(params), string(tools), sn.Code, sn.fn, string(members), string(tests), sn.Created.Format(time.RFC3339Nano))
	return err
}

const snippetColumns = `id, COALESCE(name, ''), status, description, params, tools, code, fn, members, tests, created, shape`

func scanSnippet(row interface{ Scan(...any) error }) (Snippet, error) {
	var sn Snippet
	var params, tools, members, tests, created string
	if err := row.Scan(&sn.ID, &sn.Name, &sn.Status, &sn.Description, &params, &tools, &sn.Code, &sn.fn, &members, &tests, &created, &sn.shape); err != nil {
		return sn, err
	}
	_ = json.Unmarshal([]byte(params), &sn.Params)
	_ = json.Unmarshal([]byte(tools), &sn.Tools)
	_ = json.Unmarshal([]byte(members), &sn.Members)
	_ = json.Unmarshal([]byte(tests), &sn.Tests)
	sn.Created, _ = time.Parse(time.RFC3339Nano, created)
	return sn, nil
}

// Snippet finds a snippet by id or name.
func (s *Store) Snippet(key string) (Snippet, error) {
	sn, err := scanSnippet(s.db.QueryRow(`SELECT `+snippetColumns+` FROM snippets WHERE id = ? OR name = ?`, key, key))
	if errors.Is(err, sql.ErrNoRows) {
		return sn, fmt.Errorf("no snippet %q", key)
	}
	return sn, err
}

// Snippets lists every snippet, newest first.
func (s *Store) Snippets() ([]Snippet, error) {
	rows, err := s.db.Query(`SELECT ` + snippetColumns + ` FROM snippets ORDER BY created DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Snippet
	for rows.Next() {
		sn, err := scanSnippet(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sn)
	}
	return out, rows.Err()
}

// repeated lists, per code shape with no snippet yet, the completed runs
// that called tools, when there are MinRuns of them or more.
func (s *Store) repeated() (map[string][]string, error) {
	rows, err := s.db.Query(`SELECT shape, id FROM executions WHERE status = 'completed' AND calls > 0 AND shape <> ''
AND shape NOT IN (SELECT shape FROM snippets) ORDER BY shape, started DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	var shape string
	var ids []string
	flush := func() {
		if len(ids) >= MinRuns {
			out[shape] = ids
		}
	}
	for rows.Next() {
		var sh, id string
		if err := rows.Scan(&sh, &id); err != nil {
			return nil, err
		}
		if sh != shape {
			flush()
			shape, ids = sh, nil
		}
		ids = append(ids, id)
	}
	flush()
	return out, rows.Err()
}

// Propose makes a candidate of one completed run, for code the miner
// would not find because it is not sent again word for word. params maps
// a parameter name to the value it replaces, as the code wrote it without
// quotes ("a.json", 5): every literal with that value becomes the
// parameter. The candidate is replayed against the run, and still needs a
// person to approve it.
func (c *Castwork) Propose(ctx context.Context, executionID, name, description string, params map[string]string) (Snippet, error) {
	if c.Store == nil {
		return Snippet{}, errors.New("no execution log to propose from")
	}
	if !snippetName.MatchString(name) {
		return Snippet{}, fmt.Errorf("a snippet name is lower case letters, digits, - and _: %q", name)
	}
	e, err := c.Store.Execution(executionID)
	if err != nil {
		return Snippet{}, err
	}
	if e.Status != "completed" || len(e.Calls) == 0 {
		return Snippet{}, fmt.Errorf("execution %s is %s with %d calls: propose a completed run that called tools", executionID, e.Status, len(e.Calls))
	}
	s, err := normalize(e.Code)
	if err != nil {
		return Snippet{}, err
	}
	names := make([]string, 0, len(params))
	for n := range params {
		if !identifier.MatchString(n) {
			return Snippet{}, fmt.Errorf("parameter name %q is not an identifier", n)
		}
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	at := 0
	used := map[string]Param{}
	var input []string
	for _, l := range s.lits {
		text := s.fn[l.start:l.end]
		bare := text
		if l.kind == 'S' {
			bare = text[1 : len(text)-1]
		}
		for _, n := range names {
			if params[n] != bare {
				continue
			}
			if _, ok := used[n]; !ok {
				used[n] = Param{Name: n, Type: map[byte]string{'S': "string", 'N': "number"}[l.kind], Examples: []string{text}}
				input = append(input, n+":"+text)
			}
			b.WriteString(s.fn[at:l.start])
			b.WriteString("__in." + n)
			at = l.end
			break
		}
	}
	b.WriteString(s.fn[at:])
	var list []Param
	for _, n := range names {
		p, ok := used[n]
		if !ok {
			return Snippet{}, fmt.Errorf("the code has no literal %q for parameter %s", params[n], n)
		}
		list = append(list, p)
	}
	fn := b.String()
	if rest, ok := strings.CutPrefix(fn, "async()=>"); ok {
		fn = "async(__in)=>" + rest
	} else {
		fn = "(__in)=>" + strings.TrimPrefix(fn, "()=>")
	}
	sum := sha256.Sum256([]byte("proposed\x00" + fn))
	sn := Snippet{ID: hex.EncodeToString(sum[:])[:12], Status: "candidate", Description: description, Params: list, Code: pretty(fn),
		Members: []string{e.ID}, Created: time.Now().UTC(), shape: "proposed:" + hex.EncodeToString(sum[:]), fn: fn}
	seen := map[string]bool{}
	for _, call := range e.Calls {
		if t := call.Connector + "." + call.Method; call.Connector != "cast" && !seen[t] {
			seen[t] = true
			sn.Tools = append(sn.Tools, t)
		}
	}
	sort.Strings(sn.Tools)
	if sn.Description == "" {
		sn.Description = "Calls " + strings.Join(sn.Tools, ", ")
	}
	t := Test{Execution: e.ID, Passed: true}
	if err := c.replayTest(ctx, fn, "{"+strings.Join(input, ",")+"}", e); err != nil {
		t.Passed, t.Error, sn.Status = false, err.Error(), "failed"
	}
	sn.Tests = []Test{t}
	if old, err := c.Store.Snippet(sn.ID); err == nil {
		return old, fmt.Errorf("the same snippet is already %s as %s", old.Status, old.ID)
	}
	if err := c.Store.addSnippet(sn); err != nil {
		return Snippet{}, err
	}
	if sn.Status == "candidate" {
		// The name is a suggestion; the person gives it when approving.
		sn.Name = name
	}
	return sn, nil
}
