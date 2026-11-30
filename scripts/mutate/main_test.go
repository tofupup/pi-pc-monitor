package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const source = "package a\n\nfunc Add(a, b int) int { return a + b }\n\nfunc Sub(a, b int) int { return a - b }\n"

// repo is a small git repo whose tests cover Add but not Sub.
func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":        "module example\n\ngo 1.27\n",
		"a/a.go":        source,
		"a/a_test.go":   "package a\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(1, 2) != 3 {\n\t\tt.Fatal()\n\t}\n}\n",
		"a/web/page.js": "one\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if o, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, o)
	}
	return dir
}

func run(t *testing.T, dir, list string) (bool, string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mutations")
	if err := os.WriteFile(path, []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	ok, err := mutate(dir, path, &out)
	return ok, out.String(), err
}

func TestEachMutationGetsItsOwnResult(t *testing.T) {
	for _, c := range []struct {
		name, list, want string
		ok               bool
	}{
		{"killed", "=== a/a.go: m\na + b\n---\na * b\n", "a/a.go: m: KILLED by TestAdd\n1 of 1 killed\n", true},
		{"survived", "=== a/a.go: m\na - b\n---\na * b\n", "a/a.go: m: SURVIVED\n0 of 1 killed\n", false},
		{"not a Go file", "=== a/web/page.js: m\none\n---\ntwo\n", "a/web/page.js: m: SURVIVED\n0 of 1 killed\n", false},
		{"absent", "=== a/a.go: m\na / b\n---\na * b\n", "a/a.go: m: NOT APPLIED: the old text appears 0 times\n0 of 1 killed\n", false},
		{"ambiguous", "=== a/a.go: m\nreturn a\n---\nreturn b\n", "a/a.go: m: NOT APPLIED: the old text appears 2 times\n0 of 1 killed\n", false},
		{"does not build", "=== a/a.go: m\na + b\n---\nnonsense\n", "a/a.go: m: BUILD FAILURE:", false},
		{"empty new text", "=== a/a.go: m\n + b\n---\n\n", "a/a.go: m: KILLED by TestAdd\n1 of 1 killed\n", true},
		{"no new text, then another", "=== a/a.go: m\n + b\n---\n=== a/a.go: n\na - b\n---\na * b\n", "a/a.go: m: KILLED by TestAdd\na/a.go: n: SURVIVED\n1 of 2 killed\n", false},
		{"no new text at the end", "=== a/a.go: m\n + b\n---", "a/a.go: m: KILLED by TestAdd\n1 of 1 killed\n", true},
		{"one after another", "=== a/a.go: m\na + b\n---\na * b\n\n=== a/a.go: n\na - b\n---\na * b\n", "a/a.go: m: KILLED by TestAdd\na/a.go: n: SURVIVED\n1 of 2 killed\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := repo(t)
			ok, out, err := run(t, dir, c.list)
			if err != nil || ok != c.ok || !strings.HasPrefix(out, c.want) {
				t.Errorf("got %v, %q, %v; want %v, %q", ok, out, err, c.ok, c.want)
			}
			if b, _ := os.ReadFile(filepath.Join(dir, "a/a.go")); string(b) != source {
				t.Errorf("the working tree was changed: %s", b)
			}
		})
	}
}

func TestTestsThatAlreadyFailAreRefused(t *testing.T) {
	dir := repo(t)
	if err := os.WriteFile(filepath.Join(dir, "a/a.go"), []byte(strings.Replace(source, "a + b", "a", 1)), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := run(t, dir, "=== a/a.go: m\na - b\n---\na * b\n"); err == nil {
		t.Error("mutations ran although the tests were already red")
	}
}

func TestAListThatCannotBeReadIsRefused(t *testing.T) {
	dir := repo(t)
	for _, c := range []struct{ list, want string }{
		{"", "no mutations"},
		{"=== a/a.go\na\n---\nb\n", `"a/a.go" isn't`},
		{"=== a/a.go: m\na\n", `"a/a.go: m" isn't`},
		{"=== ../a.go: m\na\n---\nb\n", "outside the repo"},
	} {
		if _, _, err := run(t, dir, c.list); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: error %v; want %q", c.list, err, c.want)
		}
	}
}

func TestAFileUsesTheNearestTests(t *testing.T) {
	dir := repo(t)
	for _, file := range []string{"pc/Pc.slnx", "pc/tool/tool.go", "a/net/Net.slnx"} {
		path := filepath.Join(dir, file)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for file, want := range map[string]suite{
		"pc/Reporter/Report.cs": {"./pc", true},
		"pc/tool/x/page.js":     {"./pc/tool", false},
		"a/web/page.js":         {"./a", false},
		"a/net/Net.cs":          {"./a/net", true},
	} {
		if got, err := suiteOf(dir, file); err != nil || got != want {
			t.Errorf("%s: got %v, %v; want %v", file, got, err, want)
		}
	}
	if _, err := suiteOf(dir, "docs/x.md"); err == nil {
		t.Error("a file with no tests above it was accepted")
	}
}

func TestDotnetFailuresAreNamedOnce(t *testing.T) {
	out := "failed PcMonitor.Tests.ReportTests.Plain (12ms)\n" +
		"failed PcMonitor.Tests.ReportTests.Cases(sensor: \"/ram (x)\", stat: \"s\") (1s 200ms)\n" +
		"failed PcMonitor.Tests.ReportTests.Cases(sensor: \"b\", stat: \"s\") (3ms)\n" +
		"  failed: 3\n"
	if got := (suite{dotnet: true}).failures(out); strings.Join(got, " ") != "Plain Cases" {
		t.Errorf("got %q", got)
	}
}
