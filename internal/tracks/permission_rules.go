package tracks

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/emilthaudal/prism/internal/store"
)

// The permission hook answers some prompts itself, without a desk turn (EMI-513): on a tier 1
// or 2 track the desk would allow them anyway (skill/desk/SKILL.md, Permission prompts). A rule
// allows the prompt once and logs it in the desk's handled log; anything no rule names still
// goes to the desk as a question. No rule ever allows on tier 3, on a track with no tier, on a
// session Emil took over, or anything the desk skill's Never allow list names: a merge, a
// deploy, an install, a push, or a path outside the track's folder. Each program's flags that
// run other programs, write elsewhere or reach another repo match no rule.

// ruleAllowed is the rule that allows the prompt of session h on its own, and the track it
// allows it for; ok is false when the desk or Emil must answer it.
func ruleAllowed(h hookInput) (track, rule string, ok bool) {
	var list []store.Session
	if withBareStore(func(st *store.Store) (err error) { list, err = st.DeskSessions(); return err }) != nil {
		return "", "", false
	}
	i := slices.IndexFunc(list, func(s store.Session) bool { return s.ID == h.SessionID })
	if i < 0 || list[i].Owner != "desk" || list[i].Track == "" {
		return "", "", false
	}
	track = list[i].Track
	v, err := getView(track)
	if err != nil {
		return "", "", false
	}
	if tier := strings.TrimSpace(v.Track.Tier); tier != "1" && tier != "2" {
		return "", "", false
	}
	dir := realPath(expandHome(strings.TrimSpace(v.Track.Dir)))
	if dir == "" || !filepath.IsAbs(dir) || dir == "/" || dir == realPath(userHome()) {
		return "", "", false
	}
	cwd := realPath(h.Cwd)
	if !filepath.IsAbs(cwd) || !underDir(cwd, dir) {
		return "", "", false
	}
	rule, ok = permissionRule(h.ToolName, h.ToolInput, cwd, dir)
	return track, rule, ok
}

// permissionRule is the rule that allows tool with input in folder dir, run from cwd.
func permissionRule(tool string, input json.RawMessage, cwd, dir string) (string, bool) {
	// Keys are read exactly as spelt: decoding into a struct would also take File_path.
	var raw map[string]json.RawMessage
	if json.Unmarshal(input, &raw) != nil {
		return "", false
	}
	field := func(k string) string {
		var v string
		_ = json.Unmarshal(raw[k], &v)
		return v
	}
	in := struct{ Command, FilePath, Path, Pattern string }{field("command"), field("file_path"), field("path"), field("pattern")}
	switch tool {
	case "Read", "Glob", "Grep", "LS":
		p := in.FilePath
		if p == "" {
			p = in.Path
		}
		if p != "" && !pathInside(p, cwd, dir) {
			return "", false
		}
		// A Glob pattern names a folder too: the part before its first wildcard.
		if tool == "Glob" {
			if strings.Contains(in.Pattern, "..") || strings.Contains(in.Pattern, "{") {
				return "", false
			}
			base := in.Pattern
			if i := strings.IndexAny(base, "*?[{"); i >= 0 {
				base = base[:i]
			}
			if (strings.HasPrefix(base, "/") || strings.HasPrefix(base, "~") || strings.Contains(base, "..")) && !pathInside(base, cwd, dir) {
				return "", false
			}
		}
		return "a read in the track's folder", true
	case "Bash":
		return bashRule(in.Command, cwd, dir)
	}
	return "", false
}

// bashRule is the rule that allows one plain command: a read, a build or test, a commit, or
// opening a PR. A command with shell syntax beyond quoting (pipes, chains, redirects,
// substitutions, variables) or an environment assignment matches no rule.
func bashRule(command, cwd, dir string) (string, bool) {
	args, ok := plainWords(command)
	if !ok || len(args) == 0 || strings.Contains(args[0], "=") || strings.Contains(args[0], "/") {
		return "", false
	}
	for _, a := range args[1:] {
		if !argInside(a, cwd, dir) {
			return "", false
		}
	}
	sub := ""
	if len(args) > 1 {
		sub = args[1]
	}
	rest := args[min(2, len(args)):]
	switch args[0] {
	case "ls", "cat", "head", "tail", "wc", "pwd", "stat", "diff":
		return "a read in the track's folder", true
	case "grep":
		return "a read in the track's folder", true
	case "rg":
		if anyArg(args[1:], "--pre", "--search-zip", "-z") {
			return "", false
		}
		return "a read in the track's folder", true
	case "find":
		if anyArg(args[1:], "-exec", "-execdir", "-ok", "-okdir", "-delete", "-fprint", "-fprint0", "-fprintf", "-fls", "-rm") {
			return "", false
		}
		return "a read in the track's folder", true
	case "git":
		if anyArg(args[1:], "--output", "--ext-diff", "--exec", "-c", "-C", "--git-dir", "--work-tree") ||
			slices.ContainsFunc(args[1:], func(a string) bool { return strings.HasPrefix(a, ":") }) {
			return "", false // a :/ pathspec reaches past the folder to the repo's root
		}
		switch sub {
		case "status", "log", "diff", "show", "blame", "rev-parse", "ls-files", "merge-base":
			return "a read in the track's folder", true
		case "add":
			return "a commit in the track's folder", true
		case "commit":
			if anyArg(rest, "--amend", "--no-verify", "-n") || shortGroupHas(rest, "n") {
				return "", false
			}
			return "a commit in the track's folder", true
		}
	case "go":
		switch sub {
		case "build", "test", "vet":
			// Flag lists such as -ldflags=-o=/x pass flags on to the compiler and linker.
			if anyArg(rest, "-o", "-exec", "-toolexec", "-overlay", "-ldflags", "-gcflags", "-asmflags", "-gccgoflags", "-modfile", "-vettool", "-pkgdir") {
				return "", false
			}
			return "a build or test in the track's folder", true
		}
	case "cargo":
		switch sub {
		case "build", "test", "check", "clippy":
			if anyArg(rest, "--config", "-Z") {
				return "", false // --config can set a linker or a target folder anywhere
			}
			return "a build or test in the track's folder", true
		}
	case "swift":
		switch sub {
		case "build", "test":
			return "a build or test in the track's folder", true
		}
	case "npm", "pnpm", "yarn", "bun":
		if sub == "test" && len(rest) == 0 {
			return "a build or test in the track's folder", true
		}
		if sub == "run" && len(rest) == 1 && slices.Contains([]string{"build", "test", "lint", "check", "typecheck"}, rest[0]) {
			return "a build or test in the track's folder", true
		}
	case "make":
		if !slices.ContainsFunc(args[1:], func(a string) bool { return !strings.HasPrefix(a, "-") }) {
			return "", false // the default target could be anything, such as install
		}
		for _, a := range args[1:] {
			if strings.HasPrefix(a, "-") && a != "-j" && !strings.HasPrefix(a, "-j") && a != "-k" && a != "-s" {
				return "", false
			}
			if !strings.HasPrefix(a, "-") && !slices.Contains([]string{"build", "test", "check", "lint", "vet"}, a) {
				return "", false
			}
		}
		return "a build or test in the track's folder", true
	case "gh":
		if sub == "pr" && len(rest) > 0 && rest[0] == "create" && ghCreateFlagsOK(rest[1:]) {
			return "opening a PR", true
		}
	}
	return "", false
}

// anyArg says whether args hold one of flags, alone or as flag=value, spelt with one dash or
// two (Go takes both), or as an abbreviation of a long flag (git takes --amen for --amend).
func anyArg(args []string, flags ...string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		if !strings.HasPrefix(a, "-") {
			return false
		}
		name, _, _ := strings.Cut(a, "=")
		long := strings.HasPrefix(name, "--")
		name = strings.TrimLeft(name, "-")
		return slices.ContainsFunc(flags, func(f string) bool {
			f = strings.TrimLeft(f, "-")
			return name == f || long && len(name) >= 2 && strings.HasPrefix(f, name)
		})
	})
}

// shortGroupHas says whether args hold a group of short flags, such as -anm, with one of letters.
func shortGroupHas(args []string, letters string) bool {
	return slices.ContainsFunc(args, func(a string) bool {
		if len(a) < 2 || a[0] != '-' || a[1] == '-' {
			return false
		}
		for _, r := range a[1:] {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
				return false
			}
		}
		return strings.ContainsAny(a[1:], letters)
	})
}

// ghFlags are the gh pr create flags a rule allows: none that reads a file (--body-file,
// --template), targets another repo (-R), opens an editor or a browser, or pushes elsewhere.
var ghFlags = []string{"--fill", "--fill-first", "--fill-verbose", "-f", "--draft", "-d", "--title", "-t",
	"--body", "-b", "--base", "-B", "--head", "-H", "--label", "-l", "--reviewer", "-r", "--assignee", "-a", "--milestone", "-m"}

// ghCreateFlagsOK says whether every flag of a gh pr create is one of ghFlags, spelt out whole:
// no group of short flags, and a value attached only to a long flag.
func ghCreateFlagsOK(args []string) bool {
	return !slices.ContainsFunc(args, func(a string) bool {
		if !strings.HasPrefix(a, "-") {
			return false
		}
		name, _, _ := strings.Cut(a, "=")
		return !slices.Contains(ghFlags, name) || !strings.HasPrefix(a, "--") && name != a
	})
}

// plainWords splits a command into its words the way the shell would, when it is one plain
// command: words, single and double quotes, and nothing else the shell would act on.
func plainWords(command string) ([]string, bool) {
	var (
		words []string
		cur   strings.Builder
		in    bool
		quote rune
	)
	for _, r := range command {
		switch {
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case quote == '"':
			switch r {
			case '"':
				quote = 0
			case '$', '`', '\\':
				return nil, false
			default:
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t':
			if in {
				words = append(words, cur.String())
				cur.Reset()
				in = false
			}
		case strings.ContainsRune(";&|<>()`$\\\n\r*?[]{}~#!", r):
			return nil, false
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	if in {
		words = append(words, cur.String())
	}
	return words, true
}

// argInside says whether a command's argument stays in dir: any path it names, alone or as
// a --flag=path value, resolves inside dir. A flag with its value attached (-F/etc/passwd,
// -Rowner/repo) can't be told from bundled short flags, so one that names a path matches no
// rule.
func argInside(a, cwd, dir string) bool {
	if strings.HasPrefix(a, "-") {
		f, v, ok := strings.Cut(a, "=")
		if strings.ContainsAny(f, "/") || strings.Contains(f, "..") || strings.HasPrefix(v, "-") {
			return false // a value that is itself a flag passes flags on, as -ldflags=-o=/x does
		}
		if !ok {
			return true
		}
		a = v
	}
	// Every word goes through pathInside, so a link inside the folder that points out of it
	// counts as outside.
	return !slices.Contains(strings.Split(a, "/"), "..") && pathInside(a, cwd, dir)
}

// pathInside says whether p, relative to cwd, resolves inside dir.
func pathInside(p, cwd, dir string) bool {
	p = expandHome(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(cwd, p)
	}
	return underDir(realPath(p), dir)
}

// realPath is p cleaned, with symlinks resolved for the longest part of it that exists.
func realPath(p string) string {
	if p == "" {
		return ""
	}
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	return filepath.Join(realPath(parent), filepath.Base(p))
}

// sessionTrack is the track of a session the desk owns, empty for any other.
func sessionTrack(session string) string {
	var list []store.Session
	if withBareStore(func(st *store.Store) (err error) { list, err = st.DeskSessions(); return err }) != nil {
		return ""
	}
	if i := slices.IndexFunc(list, func(s store.Session) bool { return s.ID == session }); i >= 0 && list[i].Owner == "desk" {
		return list[i].Track
	}
	return ""
}

// emilAllowedBefore says whether Emil's latest answer on the track to this very prompt (the
// same tool and the same whole input, as the question words it) was an allow. A later deny, or
// an answer by anyone else, leaves it to a decision again.
func emilAllowedBefore(track, question string) bool {
	if track == "" {
		return false
	}
	var qs []store.Question
	if withBareStore(func(st *store.Store) (err error) { qs, err = st.AnsweredPrompts(track, question); return err }) != nil || len(qs) == 0 {
		return false
	}
	q := qs[len(qs)-1]
	label := ""
	if q.AnswerOption > 0 {
		label = q.Answer()
	}
	return q.AnsweredBy == "emil" && (label == optAllowOnce || strings.HasPrefix(label, optAllowSession))
}

// allowByRule allows the prompt once and logs it in the desk's handled log, as the desk's own
// answer would be. When the log can't be written it still allows: the rule settled it.
func allowByRule(out io.Writer, track, rule, question string) {
	_ = withStore(func(st *store.Store) error {
		_, err := st.LogDesk(track, "answered", question, "allowed by rule: "+rule)
		return err
	})
	b, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": map[string]any{"behavior": "allow"}}})
	if err == nil {
		fmt.Fprintf(out, "%s\n", b)
	}
}
