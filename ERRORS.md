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
| `client.ErrNoHandle` | `Open` or `SumOpen` failed when it asked for the handle: the device answered with the `adscodec.ReturnCode` that comes with it. This is no proof that the device has no handles: the symbol can be unknown, access can be refused, or the device has no sum commands, when `SumOpen` fails as a whole. A code without this error is about the entry of the symbol, for which the device gave a handle. After a timeout, the device may have given a handle |
| `client.ErrHandleClosed` | The symbol handle was closed |
| `client.ErrStaleTypes` | The type table is from another device or client, or the program of the device has changed (`client.Revision`): read it again. A device without a counter of online changes does not cause it after one: see `Revision.HasOnlineChanges`. A `TypedHandle` that returned it does so from then on: close it. A write returns it with `client.ErrNotSent`. The exception is a device that refused the write itself with `adscodec.CodeSymbolVersionInvalid`: then the write was sent, and the error has that code and not `client.ErrNotSent` |
| `client.ErrProgramChanged` | The program of the device changed while `Device.Revision` read its revision: ask again. `Types` and `Types.Check` return it with `client.ErrStaleTypes` |

`Subscription.Err` also gives:

| Error | The subscription ended because |
|---|---|
| `client.ErrOverflow` | its queue was full, with `FailOnOverflow` |
| `client.ErrHandler` | its handler panicked or called `runtime.Goexit` |

`TypedHandle.Read`, `TypedHandle.Write`, `Device.ReadTyped` and `Device.WriteTyped` also return the errors of the [codecs](#codecs). Those found before the value is read or written come with `client.ErrNotSent`: the symbol was looked up, and its value was not touched. A write makes requests before it, to check the types and, for `Device.WriteTyped`, to open the symbol. When one of those fails, nothing was written: the error matches `client.ErrNotSent` and the cause, such as `client.ErrTimeout` or an `adscodec.ReturnCode`, but never `client.ErrOutcomeUnknown`. Its text says which step failed. `Device.WriteValue` does the same when it cannot open the symbol. So for a write, look at `ErrNotSent` before the return code.

## Discovery

The errors of package `discovery` have the same meaning as those of the client with the same name: `ErrNotSent`, `ErrOutcomeUnknown`, `ErrTimeout`, `ErrInvalidAnswer`, `ErrLimit`. They are values of their own.

| Error | Returned when |
|---|---|
| `discovery.ErrPasswordInClear` | `AddRoute` was called without `InsecureSendPasswordInClear`; comes with `ErrNotSent` |
| `discovery.ErrInvalidAnswer` | The answer cannot be decoded; comes with `ErrOutcomeUnknown`. For `AddRoute`, read the text: it may point to a wrong password |
| `discovery.ErrClosed` | `Serve` or `ListenAndServe` ended because of `Close`, or was called after it |
| an `adscodec.ReturnCode` | The device refused the route: 0x704 is a wrong user name or password |

A route handler answers with the `adscodec.ReturnCode` that its error wraps, and with `adscodec.CodeDeviceError` for any other error or a panic.

## Server

| Error | Returned when |
|---|---|
| `server.ErrClosed` | `Serve` or `ListenAndServe` ended because of `Close`, or was called after it |
| `server.ErrSymbol` | A symbol cannot be added, does not exist, or has another size |
| `server.ErrType` | A type cannot be added; none of the call was |

A `Handler` that returns an `adscodec.ReturnCode`, wrapped or not, sends it to the client. Any other error becomes `adscodec.CodeDeviceError`: its text stays in the server.

## Codecs

| Error | Returned when |
|---|---|
| `adscodec.ErrMalformed` | The data does not have the layout it should have, or a `.tmc` file for `tmc.Parse` is not valid |
| `adscodec.ErrUnsupportedType` | The type cannot be converted: it is not described, or `Types.Encode` cannot write it safely |
| `adscodec.ErrValue` | The value does not fit the type, or a member or an element is missing |
| `adscodec.ErrTypeLimit` | Types nest too deeply, or a value has too many parts; `Device.Types` returns it with `client.ErrLimit` |
| `ams.ErrInvalidAddress` | The text is not a canonical AMS NetID or `<NetID>:<port>` address |
| `ams.ErrShortHeader` | Fewer than `ams.HeaderLen` bytes were given |

`*adscodec.NotificationLengthError` reports a stream length that does not fit the frame. When it is 4 too small, the error of the client names the option that accepts it.
