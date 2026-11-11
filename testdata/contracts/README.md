# Contract fixtures

These four files are copies of the cross-repo contract fixtures in the PingRoom
workspace's `docs/contracts/` folder, written by the Laravel API's tests:

- `structured-ping-vectors.json`: the server's verdict on a Ping's `data` object (8 KB as PHP's escaped `json_encode`, 25 keys), an `Idempotency-Key`, and a link button label.
- `text-limits.json`: every text limit a field has on the server (Ping message and title among them).
- `ping-actions.json`: the rules for buttons on a Ping (limits, reserved labels, label and URL verdicts, and the per-Ping signing secret derivation).
- `live-templates.json`: the live card templates and the limits of their fields.

Do not edit them by hand. To refresh, copy the four files over from `docs/contracts/` in the PingRoom workspace (Laravel regenerates them with the `WRITE_*` commands named in each file's `regenerate` field), then run `go test ./...` and fix every test that names a drift.
