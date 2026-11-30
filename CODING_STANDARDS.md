# Coding standards

Read during review.

- **Every test goes red.** List a mutation that breaks the behaviour each new or
  changed test names, and run `go run ./scripts/mutate FILE` (its header gives
  the format). Run it again after the last edit. Anything but KILLED by that test
  is a finding.
