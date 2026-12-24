# Errors

Every error is wrapped; test for it with `errors.Is`.

| Error | Package | Returned when |
|---|---|---|
| `ams.ErrInvalidAddress` | `ams` | The text is not a canonical AMS NetID or `<NetID>:<port>` address |
| `ams.ErrShortHeader` | `ams` | Fewer than `ams.HeaderLen` bytes were given |
