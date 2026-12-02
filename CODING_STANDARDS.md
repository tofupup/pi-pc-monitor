# Coding standards

Read during review.

- **Every test goes red.** List mutations that break the behaviour each new or
  changed test names, one for each thing it claims ("every dial", "biggest",
  "visible"). A general name ("a cue") claims every instance: mutate each. Name
  the test in each mutation. Keep a test file's list beside it, committed and
  kept current like the tests: `KrakenTests.cs` has `KrakenTests.mut`. The
  reviewer adds their own to the author's list. Run
  `go run ./scripts/mutate FILE...` (its header gives the format), and again
  after the last edit. Anything but KILLED by that test is a finding.
- **Every test passes every run.** Run new or changed tests with `-count=10`.
  One that fails on any run is a finding: often an assertion that depends on
  the order of a map or of goroutines.
