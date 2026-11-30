# Example Reports

`reports/*.json` fix the Report's exact field names and shapes (ADR 0001). The
Kiosk's tests read them, the Reporter's tests must produce them, and the fake
Reporter reuses their shapes. They're indented here for reading; a real Report
is one compact line.

| File | Shows |
|---|---|
| `valid.json` | Every v1 Stat and three Drives, no alerts |
| `all-null.json` | Every Stat unreadable, including a known Drive's temperature |
| `many-drives.json` | Ten Drives |
| `alerts.json` | Three Critical Alerts, one of them Dismissed |
| `stopping.json` | The last Report before a clean stop |
| `unknown-fields.json` | Extra fields at every level, which the Kiosk ignores |
| `unknown-schema.json` | A `schema` the Kiosk doesn't know, so it drops the Report |

- `token` is the shared token, `run_id` is 16 random hex characters per Reporter
  start, and `seq` is an integer that rises by one per Report.
- `sent_at` is UTC and for diagnostics only.
- Stats are raw numbers, or `null` when unreadable. `drives` may be empty.
- A Drive's name, or its model used as a label, is at most 12 characters including
  any "…". Drives without a letter come last, in ordinal order of their labels.
- An alert's `id` is the occurrence: the condition key, `@`, then the alert
  file's creation time in UTC. `since` is that time as display-ready local text.
  `detail` may be empty.
- `stopping` is present, and `true`, only on the last Report before the Reporter
  stops or the PC suspends. After a suspend the same run carries on, with higher
  sequence numbers.

## Adding a field

Adding a Stat or any other field doesn't bump `schema` (ADR 0001). Add it to:

1. every example;
2. the matching list in `examples_test.go` (`statFields` for a Stat), which is
   kept by hand so that a misspelt or forgotten field fails.

Renaming or removing a field is a breaking change.
