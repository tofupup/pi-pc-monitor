// Command mutate breaks the code on purpose, one mutation at a time, in a
// throwaway copy of the working tree, and says whether the tests notice.
//
//	go run ./scripts/mutate FILE
//
// FILE holds mutations. Each replaces text that appears exactly once in a file:
//
//	=== kiosk/service.go: Blank a second late
//	10 * time.Second
//	---
//	11 * time.Second
//
// Leave out the new text to delete the old.
//
// Each one runs the tests of the package nearest above its file, and is KILLED
// (a test failed), SURVIVED, NOT APPLIED or a BUILD FAILURE. Only KILLED is a
// success. It exits 1 unless all of them are.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./scripts/mutate FILE")
		os.Exit(2)
	}
	ok, err := mutate(".", os.Args[1], os.Stdout)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if !ok {
		os.Exit(1)
	}
}

type mutation struct{ file, name, before, after string }

// mutate runs the mutations listed in list against the tree that holds dir, and
// says whether all were killed.
func mutate(dir, list string, out io.Writer) (bool, error) {
	raw, err := os.ReadFile(list)
	if err != nil {
		return false, err
	}
	mutations, err := parse(string(raw))
	if err != nil {
		return false, fmt.Errorf("%s: %w", list, err)
	}
	copied, err := copyTree(dir)
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(copied)

	// A test that's already red would kill everything.
	var checked []string
	for _, m := range mutations {
		pkg, err := packageOf(copied, m.file)
		if err != nil {
			return false, err
		}
		if slices.Contains(checked, pkg) {
			continue
		}
		checked = append(checked, pkg)
		if o, err := goTest(copied, pkg); err != nil {
			return false, fmt.Errorf("the tests of %s fail before any mutation:\n%s", pkg, o)
		}
	}

	killed := 0
	for _, m := range mutations {
		result, err := try(copied, m)
		if err != nil {
			return false, err
		}
		if strings.HasPrefix(result, "KILLED") {
			killed++
		}
		fmt.Fprintf(out, "%s: %s: %s\n", m.file, m.name, result)
	}
	fmt.Fprintf(out, "%d of %d killed\n", killed, len(mutations))
	return killed == len(mutations), nil
}

func parse(list string) ([]mutation, error) {
	var all []mutation
	for block := range strings.SplitSeq("\n"+list, "\n=== ") {
		if strings.TrimSpace(block) == "" {
			continue
		}
		head, body, _ := strings.Cut(block, "\n")
		file, name, named := strings.Cut(head, ": ")
		before, after, split := strings.Cut(body+"\n", "\n---\n")
		if !named || !split || before == "" {
			return nil, fmt.Errorf("%q isn't \"file: name\", then the old text, \"---\" and the new text", head)
		}
		if !filepath.IsLocal(file) {
			return nil, fmt.Errorf("%q is outside the repo", file)
		}
		all = append(all, mutation{file, name, before, strings.TrimRight(after, "\n")})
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

// packageOf is the nearest directory above file that holds Go files.
func packageOf(root, file string) (string, error) {
	for d := filepath.Dir(file); ; d = filepath.Dir(d) {
		if found, _ := filepath.Glob(filepath.Join(root, d, "*.go")); len(found) > 0 {
			return "./" + filepath.ToSlash(d), nil
		}
		if d == "." {
			return "", fmt.Errorf("%s is in no Go package", file)
		}
	}
}

// try applies m, runs the tests, and puts the file back.
func try(root string, m mutation) (string, error) {
	path := filepath.Join(root, m.file)
	original, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if n := strings.Count(string(original), m.before); n != 1 {
		return fmt.Sprintf("NOT APPLIED: the old text appears %d times", n), nil
	}
	mutated := strings.Replace(string(original), m.before, m.after, 1)
	if err := os.WriteFile(path, []byte(mutated), 0o644); err != nil {
		return "", err
	}
	defer os.WriteFile(path, original, 0o644)

	pkg, err := packageOf(root, m.file)
	if err != nil {
		return "", err
	}
	// Runs no tests, so it only fails if something doesn't build.
	if o, err := goTest(root, pkg, "-run", "^$"); err != nil {
		return "BUILD FAILURE:\n" + o, nil
	}
	o, err := goTest(root, pkg)
	if err == nil {
		return "SURVIVED", nil
	}
	var names []string
	for _, f := range regexp.MustCompile(`(?m)^--- FAIL: (\S+)`).FindAllStringSubmatch(o, -1) {
		names = append(names, f[1])
	}
	return strings.TrimSpace("KILLED by " + strings.Join(names, " ")), nil
}

func goTest(root, pkg string, flags ...string) (string, error) {
	cmd := exec.Command("go", append(append([]string{"test", "-count=1", "-timeout=3m"}, flags...), pkg)...)
	cmd.Dir = root
	o, err := cmd.CombinedOutput()
	return string(o), err
}
