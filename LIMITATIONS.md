# Limitations

## Not implemented

- Everything except package `ams`: ADS commands, client, server, notifications, symbols, discovery, router, ADS over MQTT and Secure ADS. See [docs/ROADMAP.md](docs/ROADMAP.md).
- `ams.ParseHeader` does not check the data length against the input or a limit; the caller must.

## Verification

- The header codec is tested against a layout written by hand from the published field table, not against another implementation or a device.
- Certification: none.
