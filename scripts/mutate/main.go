// Command mutate breaks the code on purpose, one mutation at a time, in a
// throwaway copy of the working tree, and says whether the tests notice.
//
//	go run ./scripts/mutate FILE...
//
// Each FILE holds mutations. A mutation names the test that claims the behaviour
// it breaks, and replaces text that appears exactly once in a file:
//
//	=== kiosk/service.go: Blank a second late [TestScreenGoesBlank10SecondsAfterTheLastValidReport]
//	10 * time.Second
//	---
//	11 * time.Second
//
// Leave out the new text to delete the old. Blank lines at the end of either are
// ignored. Without a test's name, any test may kill it.
//
// A mutation must still build. Where cutting a line would leave a variable or
// import unused, change the line instead: add "&& false" to a condition, or
// write b[:0] for a value.
//
// Each one runs the tests of the Go package or .NET solution nearest above its
// file, and is KILLED (the test failed), KILLED ELSEWHERE (only others did),
// SURVIVED, HUNG (no test failed within 3 minutes: give the test a time limit
// of its own), NOT APPLIED or a BUILD FAILURE. Only KILLED is a success. It
// exits 1 unless all of them are, and ends with one tally for all the files.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// hangAfter is how long the tests may run before a mutation counts as HUNG,
// and a command is stopped grace after that.
var hangAfter, grace = 3 * time.Minute, 30 * time.Second

// errHung is a command stopped for running past hangAfter.
var errHung = errors.New("hung")

// interrupted is done once Ctrl+C is pressed. The commands run in process
// groups of their own, which the terminal's Ctrl+C doesn't reach.
var interrupted = context.Background()

var errInterrupted = errors.New("interrupted")

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./scripts/mutate FILE...")
		os.Exit(2)
	}
	var stop context.CancelFunc
	interrupted, stop = signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ok, err := mutate(".", os.Args[1:], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if !ok {
		os.Exit(1)
	}
}

// mutation is one to try. test is the test that should kill it, or "" for any.
type mutation struct{ file, name, test, before, after string }

// outcome is how a mutation ended.
type outcome string

const (
	killed          outcome = "KILLED"
	killedElsewhere outcome = "KILLED ELSEWHERE"
	survived        outcome = "SURVIVED"
	hung            outcome = "HUNG"
	notApplied      outcome = "NOT APPLIED"
	buildFailure    outcome = "BUILD FAILURE"
)

// mutate runs the mutations in lists against the tree that holds dir, and
// says whether all were killed.
func mutate(dir string, lists []string, out io.Writer) (bool, error) {
	var mutations []mutation
	for _, list := range lists {
		raw, err := os.ReadFile(list)
		if err != nil {
			return false, err
		}
		listed, err := parse(string(raw))
		if err != nil {
			return false, fmt.Errorf("%s: %w", list, err)
		}
		mutations = append(mutations, listed...)
	}
	copied, err := copyTree(dir)
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(copied)

	// A test that's already red would kill everything.
	var checked []suite
	for _, m := range mutations {
		s, err := suiteOf(copied, m.file)
		if err != nil {
			return false, err
		}
		if slices.Contains(checked, s) {
			continue
		}
		checked = append(checked, s)
		if o, err := s.test(copied); err != nil {
			return false, fmt.Errorf("the tests of %s fail before any mutation:\n%s", s.dir, o)
		}
	}

	tally := map[outcome]int{}
	for _, m := range mutations {
		result, detail, err := try(copied, m)
		if err != nil {
			return false, err
		}
		tally[result]++
		fmt.Fprintf(out, "%s: %s: %s%s\n", m.file, m.name, result, detail)
	}
	fmt.Fprintf(out, "%d of %d killed", tally[killed], len(mutations))
	for _, o := range []outcome{killedElsewhere, survived, hung, notApplied, buildFailure} {
		if tally[o] > 0 {
			fmt.Fprintf(out, ", %d %s", tally[o], strings.ToLower(string(o)))
		}
	}
	fmt.Fprintln(out)
	return tally[killed] == len(mutations), nil
}

// claimant is the name of a test at the end of a mutation's.
var claimant = regexp.MustCompile(` \[(\w+)\]$`)

func parse(list string) ([]mutation, error) {
	var all []mutation
	for block := range strings.SplitSeq("\n"+list, "\n=== ") {
		if strings.TrimSpace(block) == "" {
			continue
		}
		head, body, _ := strings.Cut(block, "\n")
		file, name, named := strings.Cut(head, ": ")
		before, after, split := strings.Cut(body+"\n", "\n---\n")
		before, after = strings.TrimRight(before, "\n"), strings.TrimRight(after, "\n")
		if !named || !split || before == "" {
			return nil, fmt.Errorf("%q isn't \"file: name\", then the old text, \"---\" and the new text", head)
		}
		if !filepath.IsLocal(file) {
			return nil, fmt.Errorf("%q is outside the repo", file)
		}
		test := ""
		if found := claimant.FindStringSubmatch(name); found != nil {
			test, name = found[1], strings.TrimSuffix(name, found[0])
		}
		all = append(all, mutation{file, name, test, before, after})
	}
	if len(all) == 0 {
		return nil, errors.New("no mutations")
	}
	return all, nil
}

// copyTree copies every file git tracks or would add, as it is now.
func copyTree(dir string) (string, error) {
	top, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", fmt.Errorf("finding the repo: %w", err)
	}
	root := strings.TrimSpace(string(top))
	files, err := exec.Command("git", "-C", root, "ls-files", "-z", "-co", "--exclude-standard").Output()
	if err != nil {
		return "", fmt.Errorf("listing the repo's files: %w", err)
	}
	to, err := os.MkdirTemp("", "mutate-")
	if err != nil {
		return "", err
	}
	for f := range strings.SplitSeq(strings.TrimRight(string(files), "\x00"), "\x00") {
		b, err := os.ReadFile(filepath.Join(root, f))
		if errors.Is(err, os.ErrNotExist) {
			continue // deleted but not committed
		}
		if err == nil {
			err = os.MkdirAll(filepath.Dir(filepath.Join(to, f)), 0o755)
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(to, f), b, 0o644)
		}
		if err != nil {
			os.RemoveAll(to)
			return "", err
		}
	}
	return to, nil
}

// suite is the tests that cover a file: a Go package's or a .NET solution's.
type suite struct {
	dir    string
	dotnet bool
}

// suiteOf is the suite in the nearest directory above file that has one.
func suiteOf(root, file string) (suite, error) {
	for d := filepath.Dir(file); ; d = filepath.Dir(d) {
		dir := "./" + filepath.ToSlash(d)
		if found, _ := filepath.Glob(filepath.Join(root, d, "*.slnx")); len(found) > 0 {
			return suite{dir, true}, nil
		}
		if found, _ := filepath.Glob(filepath.Join(root, d, "*.go")); len(found) > 0 {
			return suite{dir, false}, nil
		}
		if d == "." {
			return suite{}, fmt.Errorf("%s is in no Go package or .NET solution", file)
		}
	}
}

// build runs no tests, so it only fails if something doesn't build.
func (s suite) build(root string) (string, error) {
	if s.dotnet {
		return command(filepath.Join(root, s.dir), "dotnet", "build")
	}
	return s.test(root, "-run", "^$")
}

func (s suite) test(root string, flags ...string) (string, error) {
	if s.dotnet {
		return command(filepath.Join(root, s.dir), "dotnet", append([]string{"test", "--no-ansi"}, flags...)...)
	}
	return command(root, "go", append(append([]string{"test", "-count=1", "-timeout=" + hangAfter.String()}, flags...), s.dir)...)
}

var (
	goFailure     = regexp.MustCompile(`(?m)^--- FAIL: (\S+)`)
	dotnetFailure = regexp.MustCompile(`(?m)^failed [\w.]*?(\w+)(?:\(.*\))? \(`)
)

// failures names the tests that failed, once each.
func (s suite) failures(output string) []string {
	pattern := goFailure
	if s.dotnet {
		pattern = dotnetFailure
	}
	var names []string
	for _, f := range pattern.FindAllStringSubmatch(output, -1) {
		if !slices.Contains(names, f[1]) {
			names = append(names, f[1])
		}
	}
	return names
}

// command runs a command in dir. Go's tests stop themselves at hangAfter, and
// a slower command, such as .NET's tests, which have no limit, is stopped.
func command(dir, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(interrupted, hangAfter+grace)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	stopsWithChildren(cmd)
	cmd.WaitDelay = 10 * time.Second
	o, err := cmd.CombinedOutput()
	if interrupted.Err() != nil {
		return string(o), errInterrupted
	}
	if ctx.Err() != nil || strings.Contains(string(o), "panic: test timed out after") {
		return string(o), errHung
	}
	return string(o), err
}

// try applies m, runs the tests, and puts the file back. The detail follows the
// outcome in what's printed.
func try(root string, m mutation) (result outcome, detail string, err error) {
	path := filepath.Join(root, m.file)
	original, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	if n := strings.Count(string(original), m.before); n != 1 {
		return notApplied, fmt.Sprintf(": the old text appears %d times", n), nil
	}
	mutated := strings.Replace(string(original), m.before, m.after, 1)
	if err := os.WriteFile(path, []byte(mutated), 0o644); err != nil {
		return "", "", err
	}
	defer os.WriteFile(path, original, 0o644)

	tests, err := suiteOf(root, m.file)
	if err != nil {
		return "", "", err
	}
	o, err := tests.build(root)
	if errors.Is(err, errInterrupted) {
		return "", "", err
	}
	if err != nil {
		return buildFailure, ":\n" + o, nil
	}
	o, err = tests.test(root)
	if errors.Is(err, errInterrupted) {
		return "", "", err
	}
	if err == nil {
		return survived, "", nil
	}
	if errors.Is(err, errHung) {
		return hung, fmt.Sprintf(": no test failed within %v", hangAfter), nil
	}
	names := tests.failures(o)
	by := strings.TrimRight(" by "+strings.Join(names, " "), " ")
	if m.test != "" && !slices.Contains(names, m.test) {
		return killedElsewhere, ", not by " + m.test + ":" + by, nil
	}
	return killed, by, nil
}
