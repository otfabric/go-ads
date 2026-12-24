# Errors

Every error is wrapped; test for it with `errors.Is`.

## A request of the client

A failed request matches `client.ErrNotSent`, `client.ErrOutcomeUnknown` or an `adscodec.ReturnCode`:

| Error | What the device did |
|---|---|
| `client.ErrNotSent` | Nothing: no byte of the request was sent |
| `client.ErrOutcomeUnknown` | Unknown: it may have carried the request out. Read back before you repeat a write |
| an `adscodec.ReturnCode`, such as `adscodec.CodeSymbolNotFound` | It answered with this code |

A sum command has two levels: the error of the call is for the command as a whole, and `adscodec.SumResult.Err` for one item. Check both.

The reason comes with the first two:

| Error | Returned when |
|---|---|
| `client.ErrTimeout` | A time limit passed; matches `context.DeadlineExceeded` too |
| `context.Canceled` | The context of the call was cancelled |
| `client.ErrClosed` | The client was closed, before or during the call |
| `client.ErrConnectionLost` | The connection ended without `Close` |
| `client.ErrInvalidAnswer` | The answer does not fit the request, or cannot be decoded |
| `client.ErrLimit` | A limit of the client was reached |
| `client.ErrHandleClosed` | The symbol handle was closed |

`Subscription.Err` also gives:

| Error | The subscription ended because |
|---|---|
| `client.ErrOverflow` | its queue was full, with `FailOnOverflow` |
| `client.ErrHandler` | its handler panicked or called `runtime.Goexit` |

## Server

| Error | Returned when |
|---|---|
| `server.ErrClosed` | `Serve` or `ListenAndServe` ended because of `Close`, or was called after it |
| `server.ErrSymbol` | A symbol cannot be added, does not exist, or has another size |

A `Handler` that returns an `adscodec.ReturnCode`, wrapped or not, sends it to the client. Any other error becomes `adscodec.CodeDeviceError`: its text stays in the server.

## Codecs

| Error | Returned when |
|---|---|
| `adscodec.ErrMalformed` | The data does not have the layout it should have |
| `adscodec.ErrUnsupportedType` | The type is not an elementary type or string |
| `adscodec.ErrValue` | The value does not fit the type |
| `ams.ErrInvalidAddress` | The text is not a canonical AMS NetID or `<NetID>:<port>` address |
| `ams.ErrShortHeader` | Fewer than `ams.HeaderLen` bytes were given |

`*adscodec.NotificationLengthError` reports a stream length that does not fit the frame. When it is 4 too small, the error of the client names the option that accepts it.
