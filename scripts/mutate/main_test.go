package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func run(t *testing.T, dir string, lists ...string) (bool, string, error) {
	t.Helper()
	var paths []string
	for i, list := range lists {
		path := filepath.Join(t.TempDir(), fmt.Sprint("mutations", i))
		if err := os.WriteFile(path, []byte(list), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	var out strings.Builder
	ok, err := mutate(dir, paths, &out)
	return ok, out.String(), err
}

func TestEachMutationGetsItsOwnResult(t *testing.T) {
	for _, c := range []struct {
		name, list, want string
		ok               bool
	}{
		{"killed", "=== a/a.go: m\na + b\n---\na * b\n", "a/a.go: m: KILLED by TestAdd\n1 of 1 killed\n", true},
		{"survived", "=== a/a.go: m\na - b\n---\na * b\n", "a/a.go: m: SURVIVED\n0 of 1 killed, 1 survived\n", false},
		{"not a Go file", "=== a/web/page.js: m\none\n---\ntwo\n", "a/web/page.js: m: SURVIVED\n0 of 1 killed, 1 survived\n", false},
		{"absent", "=== a/a.go: m\na / b\n---\na * b\n", "a/a.go: m: NOT APPLIED: the old text appears 0 times\n0 of 1 killed, 1 not applied\n", false},
		{"ambiguous", "=== a/a.go: m\nreturn a\n---\nreturn b\n", "a/a.go: m: NOT APPLIED: the old text appears 2 times\n0 of 1 killed, 1 not applied\n", false},
		{"does not build", "=== a/a.go: m\na + b\n---\nnonsense\n", "a/a.go: m: BUILD FAILURE:", false},
		{"empty new text", "=== a/a.go: m\n + b\n---\n\n", "a/a.go: m: KILLED by TestAdd\n1 of 1 killed\n", true},
		{"no new text, then another", "=== a/a.go: m\n + b\n---\n=== a/a.go: n\na - b\n---\na * b\n", "a/a.go: m: KILLED by TestAdd\na/a.go: n: SURVIVED\n1 of 2 killed, 1 survived\n", false},
		{"no new text at the end", "=== a/a.go: m\n + b\n---", "a/a.go: m: KILLED by TestAdd\n1 of 1 killed\n", true},
		{"by the test it names", "=== a/a.go: m [TestAdd]\na + b\n---\na * b\n", "a/a.go: m: KILLED by TestAdd\n1 of 1 killed\n", true},
		{"only by another test", "=== a/a.go: m [TestOther]\na + b\n---\na * b\n", "a/a.go: m: KILLED ELSEWHERE, not by TestOther: by TestAdd\n0 of 1 killed, 1 killed elsewhere\n", false},
		{"by one test whose name starts another's", "=== a/a.go: m [TestAd]\na + b\n---\na * b\n", "a/a.go: m: KILLED ELSEWHERE", false},
		{"not by a .NET-style name", "=== a/a.go: m [Adds]\na + b\n---\na * b\n", "a/a.go: m: KILLED ELSEWHERE, not by Adds: by TestAdd\n", false},
		{"brackets that name no test", "=== a/a.go: m [x y]\na + b\n---\na * b\n", "a/a.go: m [x y]: KILLED by TestAdd\n1 of 1 killed\n", true},
		{"blank lines after both texts", "=== a/a.go: m\nfunc Add(a, b int) int { return a + b }\n\n\n---\nfunc Add(a, b int) int { return a * b }\n\n\n", "a/a.go: m: KILLED by TestAdd\n1 of 1 killed\n", true},
		{"blank lines after the old text only", "=== a/a.go: m\nfunc Add(a, b int) int { return a + b }\n\n\n---\nfunc Add(a, b int) int { return a * b }\n", "a/a.go: m: KILLED by TestAdd\n1 of 1 killed\n", true},
		{"blank lines after the new text only", "=== a/a.go: m\nfunc Add(a, b int) int\n---\nvar b = 9\n\nfunc Add(a, _ int) int\n\n\n", "a/a.go: m: KILLED by TestAdd\n1 of 1 killed\n", true},
		{"one after another", "=== a/a.go: m\na + b\n---\na * b\n\n=== a/a.go: n\na - b\n---\na * b\n", "a/a.go: m: KILLED by TestAdd\na/a.go: n: SURVIVED\n1 of 2 killed, 1 survived\n", false},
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

func TestAMutationThatHangsTheTestsIsHung(t *testing.T) {
	defer func(was time.Duration) { hangAfter = was }(hangAfter)
	hangAfter = 2 * time.Second

	start := time.Now()
	ok, out, err := run(t, repo(t), "=== a/a.go: m [TestAdd]\na + b\n---\nfunc() int { for {} }()\n")

	// Stopped by Go's own limit, not left spinning until it's killed.
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("took %v", took)
	}
	want := "a/a.go: m: HUNG: no test failed within 2s\n0 of 1 killed, 1 hung\n"
	if ok || err != nil || out != want {
		t.Errorf("got %v, %q, %v; want false, %q", ok, out, err, want)
	}
}

func TestSeveralListsShareOneTally(t *testing.T) {
	killed := "=== a/a.go: k\na + b\n---\na * b\n"
	survived := "=== a/a.go: s\na - b\n---\na * b\n"
	broken := "=== a/a.go: b\na + b\n---\nnonsense\n"
	absent := "=== a/a.go: n\na / b\n---\na * b\n"

	ok, out, err := run(t, repo(t), killed+survived, killed+broken, survived+absent)

	want := "\n2 of 6 killed, 2 survived, 1 not applied, 1 build failure\n"
	if ok || err != nil || !strings.HasSuffix(out, want) {
		t.Errorf("got %v, %q, %v; want it to end %q", ok, out, err, want)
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
