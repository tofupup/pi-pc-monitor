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

Give the fake Reporter a script to see the Screen go Blank and wake, or to send
datagrams the Kiosk must drop (`-h` lists the kinds):

```sh
go run ./kiosk/cmd/fake-reporter valid:5 silent:15 wrong-token:5 malformed:5 stale:5 valid:5 stopping silent:5
```

To see "—" for every Stat, then the smaller text that many Drives get:

```sh
go run ./kiosk/cmd/fake-reporter valid:5 all-null:10 many-drives:10
```

Save what the Screen shows as a PNG, here with every temperature red:

```sh
go run ./scripts/screenshot /tmp/hot.png hot
```

`examples/reports` holds the example Reports that fix the Report's format.
