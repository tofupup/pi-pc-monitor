# pi-pc-monitor
Send PC stats to a remote Raspberry PI to display

## Developing

The Kiosk and the fake Reporter need only [Go](https://go.dev/dl/), at the
version in `go.mod` (or `mise install`). The page tests also need Chromium or
Google Chrome on the `PATH`.

Run everything CI checks on every push with `scripts/check` (or
`mise run check`). To run the tests alone:

```sh
go test ./...          # everything
go test ./kiosk        # the Kiosk's service: UDP Reports in, page state out
go test ./kiosk/web    # the page, in headless Chromium
```

See live values without a PC or a Pi:

```sh
printf 'token = "example-token"\n' > /tmp/kiosk.toml
go run ./kiosk/cmd/pcmon-kiosk --config /tmp/kiosk.toml
go run ./kiosk/cmd/fake-reporter    # in a second terminal
```

Then open <http://127.0.0.1:47801> at 1024x600.

`examples/reports` holds the example Reports that fix the Report's format.
