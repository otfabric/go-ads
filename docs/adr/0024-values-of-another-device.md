# ADR 0024: A server whose values belong to another device

- Status: Proposed
- Date: 2026-12-31

## Context

A gateway shows the variables of another device as symbols of a `server.Server`. It has two needs that the server does not meet for symbols in its memory:

- **A write has to be accepted first.** The memory takes what a client writes, and the application learns of it from an event without the value. The other device can refuse the value, limit it, or be away. The client was told that the write succeeded.
- **A value can be unknown.** When the other device does not answer, its last value stays in the memory. A client reads it as the value of now.

`HandleSymbol` has handlers for both, but such a symbol is not in the symbol table and no client can subscribe to it. An `Authorizer` does not get the data. `SetFaults` is for tests: it is asked about requests and not about values, has one code for each request, and says nothing to subscriptions.

## Decision

### Writes

1. **`Server.HandleWrite` sets one function for the server**, which is asked before the memory takes a Write. It gets the request, and for each symbol that the bytes touch its name, the place in it and the bytes. One Write is one question, also when it goes over several symbols by address: it is taken as a whole or not at all, as [ADR 0003](0003-secure-defaults.md) has it for the permission.
2. **`table.write` and `table.writeStream` stay the only way.** They check the permission before the question, and again after it.
3. **It runs as a `Handler`**: in a handler slot, with the timeout of handlers, and outside the locks. A sum with a write to the memory runs in one slot, item by item, as one with an index group of the application does.
4. **What the application sets stays.** A value that it sets at the same place after the question was put is newer than that of the client. Otherwise a value that the other device limits, and reports before the answer to the write is through, would be overwritten by the one that the client sent.
5. **A program that was replaced meanwhile takes nothing**, as for a request with a region of the old one: the client gets 0x711.

### Values that cannot be read

6. **`Server.SetUnreadable` gives symbols a code**, and `CodeOK` takes it away. It is kept for the bytes and not for the names. So a read by address, by handle or by name, of a bit, a part or the whole, needs no rule of its own: it gets the code of the first byte that has one.
7. **The code and the bytes are looked at in one moment.** A client never reads a value that was set after its symbol could not be read any more.
8. **A subscription stays, and the client gets one sample without data.** Without it, a client goes on showing the last value. After that, the first value is sent whatever it is. It has a frame of its own, behind the samples from before, and is not left out when the client is slow.
9. **A new subscription is accepted, and has no sample until there is a value.** The sample without data takes back a value that a client has, and this one has none.
10. **A program brings the codes of its symbols with it**, in `Program.Unreadable`. A new symbol begins with the start value, so with a call of `SetUnreadable` after `OnlineChange` or `Restart` a client could read zeros in between. The codes that are kept with a value come first, and those of the program go over them: `CodeOK` there makes a kept symbol readable again.

## What a client makes of a sample without data

Beckhoff documents it for one case only: "If your handle becomes invalid, one notification without data will be send once as advice" ([ADS device notification](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/115883019.html)). Point 8 uses it for a subscription that lives on, which **no document describes**.

| Client | What it does | Known from |
|---|---|---|
| Beckhoff's .NET client | It reports `AdsInvalidNotificationException` with `AdsNotificationError`, and raises `AdsNotificationsInvalidated`, so that the program gives the handle up. **Whether it passes on later samples of the handle is not known** | [AdsInvalidNotificationException](https://infosys.beckhoff.com/content/1033/tc3_ads.net/9408184075.html), [AdsNotificationsInvalidated](https://infosys.beckhoff.com/content/1033/tc3_ads.net/12209122059.html). Not tried |
| AdsLib since [bb4c0df6](https://github.com/Beckhoff/ADS/commit/bb4c0df67bf8c6a8c2fc9a79f98080f74fd297cc) (2026-12-17) | It calls the program with `cbSampleSize` 0, and goes on with the subscription | Its source. Not tried |
| AdsLib before that, and what is built on it | It drops the sample, and what is behind it in the frame, with a line in its log. The program learns nothing, and gets later samples. Hence the frame of its own in point 8 | Its source and the message of that commit. Not tried |
| `client.Subscription` of this module | The handler gets the sample, and later ones | Test |
| `client.Session` of this module | It takes it for the end: a `Gap`, and another subscription. It does not release the one before, so each interruption leaves a subscription and a handle at the server until the connection ends. `client.WithPruning` deletes the subscription | Test |
| `Router.Forward`, and a program at a port of a `Router` | They pass the sample on and give the subscription up: **later samples do not reach the client** | Source of this module |

Point 9 follows from the same table. If a new subscription began with a sample without data, `client.Session` would subscribe without a pause, and leave one more each time. If it was refused with the code, a client that does not try again would never have the value.

## Alternatives

- **The subscription ends**, as for a symbol that is gone. That is what the documentation describes, nothing is left behind, and it works through a forwarding router. But only a client that subscribes again has the value later, and a plain one does not.
- **No sample at all.** Every client goes on with the last value and takes it for the current one.
- **A handler for each symbol.** The table would have a function for each of thousands of symbols, which all do the same.

## Tests

- Each way to write, with a refusal and without one: by address, by handle, a part, the middle of a symbol, a bit, two symbols, a `VARIANT`, and the items of a sum.
- Two writes at once, a value that the application sets meanwhile, a timeout, a panic, and an online change while the application is asked.
- Each way to read, each form of a sum, subscriptions on change, cyclic and with a delay, 400 at once, an online change and a restart.
- A program with codes of its own, one that is not valid, and a client that reads and subscribes while a new symbol comes and goes: it never has the zeros.
- Reads, sums, writes and samples while values and codes change, with the race detector.
