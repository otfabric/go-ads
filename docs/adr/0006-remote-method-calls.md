# ADR 0006: Remote method calls

- Status: Accepted (maintainer, 2026-12-25), with the amendments of the review. Decisions 1, 6, 12 and 13 were made more precise after the review of the implementation
- Date: 2026-12-25

## Context

A method of a function block with the attribute [`TcRpcEnable`](https://infosys.beckhoff.com/content/1033/tc3_plc_intro/7145472907.html) can be called through ADS. A call runs code in the controller, so it is a change with effects that nobody outside the PLC program knows.

What is known, and from where:

| Subject | Known | Source |
|---|---|---|
| Address | A handle for `Path.instance#Method`, then ReadWrite to 0xF005 with the handle as index offset | [PLC method call](https://infosys.beckhoff.com/content/1033/tc3_adssamples_net/18014399555831179.html), Beckhoff's [PLC sample](https://github.com/Beckhoff-USA-Community/PLC-to-PLC-ADS-RPC) |
| When it runs | After the PLC program, in the computing time left in the cycle. A method that takes longer can exceed the cycle time | The first page above |
| Inputs | All in one block, in the order of the declaration, without padding | Observed with the server of Beckhoff.TwinCAT.Ads 8.0.123; the source of ads-client 2.2.0 does the same |
| Result | The return value, then the outputs in the order of the declaration, without padding | The same. The example that ads-client documents, a BOOL followed by three REAL, fits |
| Description | In the type table, behind the members: name, return type, flags, and name, type, size and direction of each parameter | ads-client and PLC4X; the table of the .NET server agrees |
| `.tmc` files | `RpcEnable` on the name of a method, `RpcDirection` on the type of a parameter | A file of TwinCAT in `tmc/testdata` |

Beckhoff publishes neither the layout of the data nor that of the description. **Nothing here was tried with a TwinCAT device.** The type table recorded from TwinCAT 3.1.4026 in `adscodec/testdata` has no callable method.

Three observations with the .NET server shape the decision:

- **It runs a method whose input has the wrong layout.** With padded input, 18 bytes for 11, the method ran with `LREAL` 0 for 1.5, and the answer was a success. So an outdated description does not fail: it runs code with wrong values.
- **It runs the method before it looks at the length of the result.** With room for 2 bytes and a result of 11, it sent all 11. An answer that cannot be used does not mean that nothing happened.
- `Path.instance#Method` has a handle and no entry in the symbol table: 0xF009 answers 0x710.

## Decision

### Client

1. A method is opened with the types, as a symbol is with `OpenTyped`. There is no typed call without a table and no way to pass another table later.

   ```go
   m, err := device.OpenMethod(ctx, types, "Main.pump", "Start")
   result, err := m.Call(ctx, map[string]any{"speed": 1200, "ramp": true})
   // result.Return, result.Outputs["accepted"]
   err = m.Close(ctx)
   ```

   | Name | Purpose |
   |---|---|
   | `Device.OpenMethod` | Reads the entry of the instance, finds the method in its type and gets the handle, with the revision compared before and after. Returns a `MethodHandle` |
   | `MethodHandle.Call` | One call |
   | `MethodHandle.Method`, `Types`, `Revision`, `Check`, `Close` | As for `TypedHandle` |
   | `Device.CallMethod` | Opens, calls and closes, with the same code |

   There is no separate API for bytes: `Device.ReadWrite` can already do that.

   `#` is reserved for the address, `instance#method`. An instance or a method whose name is empty, or has a `#` or a zero byte in it, is refused before anything is sent, and so is a method when the type lists another one that differs in upper and lower case only. Client and server use the same functions for this.

2. Every input must be given, by its name. A missing one, an unknown one or a value that does not fit is an error with `ErrNotSent`. Nothing gets a default.

3. The order of a call:

   | Step | When it fails |
   |---|---|
   | Convert the inputs | `ErrNotSent` |
   | Compare the revision | `ErrNotSent`, and `ErrStaleTypes` for a change |
   | Send, once | See decision 4 |
   | Compare the revision again, before the result is converted | `ErrMethodResultUnavailable` |
   | Convert the result | `ErrMethodResultUnavailable` |

   This is the same best effort as for a write. An online change between the check and the call stays possible, and here it can run a method with the wrong inputs.

4. An error tells what is known about the call. Exactly one of these holds:

   | Situation | Result of `Call` |
   |---|---|
   | The inputs or a check before the call failed, or the call was cancelled before the writer took the request | `ErrNotSent` |
   | A timeout, a cancelled context or a lost connection after that | `ErrOutcomeUnknown` |
   | The device answered with any ADS error | `ErrOutcomeUnknown`, with the `adscodec.ReturnCode` |
   | The device answered with success, and the result cannot be returned safely | `ErrMethodResultUnavailable`, new |
   | The device answered with success, and the result is valid | The result |

   - No ADS error is an exception. Beckhoff says what the codes mean, and not that the method did not run.
   - 0x711 also marks the shared `Types` as stale. That says nothing about the call.
   - `ErrMethodResultUnavailable` means that the device acknowledged the call. It does not say that a machine did what the method is for.
   - The error of a check never brings its own outcome along. When the check after an acknowledged call times out, the error matches `ErrMethodResultUnavailable` and `ErrTimeout`, and not `ErrOutcomeUnknown`. When the check before the call times out, it matches `ErrNotSent` and `ErrTimeout`.
   - An error of the release of a handle does not change the outcome of a call.
   - A return value of `FALSE` or an error number of the program is a result, not an error.

5. **A call is never repeated**, whatever the error, and is not sent on another handle. The documentation says that a method that starts something should take an identifier from the caller, so that the program can recognise a repetition.

6. The library refuses what it cannot send or read safely. It looks at the inputs, the outputs and the return value when the method is opened, so nothing runs whose result it could not read:
   - a method flagged as not callable
   - pointers, references, interfaces and `VAR_IN_OUT`, also inside a structure or an array in one
   - parameters whose length is in another one (`TcRpcLengthIs`)
   - an array as a parameter or return value, not inside a structure. The author of ads-client advises against them, and no source shows their bytes
   - a type that `Types.Encode` refuses, for an output too
   - a type that the table does not describe down to its elementary types. An ADS data type ID alone is not enough: an interface can have that of an integer
   - a flag of a type or of a member that says that there is an address, such as 0x400 for an interface pointer, and every flag that is not known to be harmless
   - a description that contradicts itself, such as a data type ID of `LREAL` for a `ULINT`. That holds for every reference to a type, through aliases too. TwinCAT describes a `BOOL` as a `BYTE`, and that is accepted
   - a parameter whose size differs from that of its type in the table

   The descriptions are checked themselves, on every level. That a value of zeros can be converted there and back does not show that it is safe. More types follow when there is enough evidence for them.
7. A call is not an item of a sum command.
8. On a device without a counter of online changes, a call needs an explicit opt-in: `OpenMethod` and `CallMethod` fail with `ErrNoOnlineChangeDetection` and `ErrNotSent`, unless the application passes `AllowUndetectedOnlineChange()`. Typed reads and writes have no such rule. A call does, because an outdated description runs code with wrong inputs.
9. A `MethodHandle` follows the rules of a `TypedHandle`: it holds a `Handle`, `Close` waits for calls that are running, and what it learns about a change counts for everything with the same `Types`.

### Codec

10. `adscodec.DataType` gets `Methods`. A description of methods that is not as expected leaves the entry usable for values, and `OpenMethod` fails with `ErrMalformed`; it does not guess. The decoder checks each length before it allocates, and has a fuzz target.
11. A type with methods is still refused by `Types.Encode`, as now.

### Server

12. A call changes state, also one without inputs and outputs. The application registers a handler for each method. Without one, a method in the type table answers 0x701. This is the rule of ADR 0003. The filter for clients applies before.

    ```go
    err := s.HandleMethod("Main.pump", "Start", func(ctx context.Context, c server.Call) (server.Result, error) { … })
    ```

    A method can only be registered when everything about its values is in the type table. As long as it has a handler, the server refuses a type or a symbol that would change its address or its values. Converting with new types instead would give an application values that it does not expect. A handle belongs to one instance: when its name stands for another one later, a call answers 0x711.

13. The server is stricter than the .NET one. Before the handler runs, it checks that the input has exactly the declared size and that the client asked for at least the declared size of the result. Otherwise the answer is 0x705, and the handler does not run. It converts the inputs in the handler slot, and the memory for that counts against `Limits.Memory`: a busy server refuses a call before it does any work for it.
14. What the handler returns can only be checked after it ran. When that does not fit the declaration, the answer is 0x700, device error, and the server reports an event. The client gets `ErrOutcomeUnknown`, which is right: the handler did run.
15. A handler runs outside locks and counts against `Limits.Handlers` (ADR 0004). It changes symbols with the methods of `Server`, as the rest of the application does, so `table.write` stays the only way for a client to change one.

### Evidence

16. ads-interop gets a fixture with methods first, in a minor version of its contract. The cases: mixed sizes that would show padding, outputs between inputs, a structure, a string, a method without parameters or result, wrong lengths.

    | Client | Server |
    |---|---|
    | go-ads | Beckhoff.TwinCAT.Ads |
    | Beckhoff.TwinCAT.Ads, ads-client | go-ads |

    ads-client asks for 0xFFFFFFFF bytes where the .NET server wants the exact number, and gets 0x705. The adapter of ads-interop gets the handle itself, so that these two test each other too.

17. Method calls are **experimental** until they are validated with TwinCAT. The documentation of v0.8.0 says so, names the implementations they were tested with, and lists the layout as observed. Amended in December 2026: v1.0.0 does not wait for a test with a device ([roadmap](../ROADMAP.md#evidence)). Method calls stay experimental in it.

## Consequences

- One call of an open method costs 17 requests with TwinCAT 3: a revision before, the call, and a revision after. An application that calls often keeps the `MethodHandle` open; the checks remain.
- Errors that mean "refused" in practice, such as 0x710, are reported as unknown with their code. That is the safe side: the caller looks at the state of the machine before it calls again.
- **A call is no transaction.** The method runs in the time left in a PLC cycle, and can cause real-time overruns. That scheduling promises neither that a method is atomic nor that other PLC tasks do not see or change the same variables meanwhile. The PLC program has to provide both.
- The transactions planned after v0.8.0 can use a call to start one, and need more than that: the program has to apply the values as a whole, and to check that the caller knows its current layout, because the client cannot close the gap in decision 3. That gets a record of its own.
- adsctl gets `methods` to list and `call` to run one with `--yes`, after this release.

## Alternatives

- **Inputs as a list by position.** Shorter, but two values of the same type can be swapped without an error.
- **A method as a `TypedHandle`.** `Read` and `Write` have no meaning for a method.
- **Any ADS error means that the method did not run**, or only 0x701, 0x702, 0x710 and 0x711, as the first draft had it. Simple for callers, but no source says so. The caller would repeat a call that may have run.
- **No check after the call.** Saves eight requests. A result could then be converted with the types of another program, which `TypedHandle.Read` does not allow either.
- **Accept arrays because the bytes are probably the elements in order.** To be revisited with evidence from a device.
- **Wait for a TwinCAT device before starting.** The layout is supported by two independent implementations, and the checks above limit what a mistake can do. The missing evidence is stated instead.

## Open questions for a device

1. Do the inputs and the result have no padding there too?
2. Does the table list the methods that a function block inherits? If not, `OpenMethod` does not find them.
3. What does the device answer for a wrong input length, and does the method run?
4. What does a handle of a method answer after an online change?
