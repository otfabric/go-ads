# ADR 0008: Several devices behind one address, and a session that reconnects

- Status: Accepted (maintainer, 2026-12-26)
- Date: 2026-12-26

## Context

Two things keep go-ads out of gateways and programs that run unattended. A server is one device, although TwinCAT has several behind one address. And a client ends with its connection, so every application writes its own way back.

### What Beckhoff specifies

| What | Source |
|---|---|
| A message router manages and distributes all messages, in the system and over the TCP/IP connections | [TE1000](https://download.beckhoff.com/download/document/automation/twincat3/TwinCAT_3_ADS_INTRO_EN.pdf) 2.6.2, section 2 |
| A device is identified by its NetID and its port. The port identifies it within one router. The NetID is unique for all partners | TE1000, section 3 |
| Port 1 is the router. 25000 to 25999 are reserved for ADS servers, 26000 to 26999 are private for customers, 32768 to 65535 are reserved for ADS clients | TE1000, section 3 |
| A client gets a variable port when it first accesses the router | TE1000, section 3 |
| 0x6: the target port was not found, the server is not started or not reachable. 0x7: the target machine was not found, there is no route. 0x12: the port is disabled, the system service is not started | [ADS return codes](https://infosys.beckhoff.com/content/1033/tcnci/374277003.html) |
| Notifications have to be registered again after the TwinCAT system was stopped, because the component that keeps them is removed from memory | [TcAdsDll, router and PLC state](https://infosys.beckhoff.com/content/1033/tcadsdll2/12466682635.html) |
| A handle that became invalid gives one notification without data | [ADS device notification](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/115883019.html) |
| After a download the symbols can have changed (0x711). The remedy is a new handle | [AdsErrorCode](https://infosys.beckhoff.com/content/1033/tc3_ads.net/9408165643.html) |
| The .NET client answers every request at once with an error for 21 s after it noticed a lost connection, longer than the 20 s of an Ethernet timeout. After that the connection can come back. When it tries is not said | [ResurrectionTime](https://infosys.beckhoff.com/content/1033/tcadsnetref/7313350795.html) |

### What we found no specification for

- **How a program registers with a local router.** `AdsPortOpen` is documented as a function, not on the wire. The two bytes of the AMS/TCP header that other clients use for it are specified as [reserved, and must be 0](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/115846283.html).
- How many TCP connections there are for a route. ADR 0002 has what was observed.
- Whether a device keeps notifications and handles when only the connection is lost, and what the .NET client restores.

## Decision

### Several devices behind one address

1. `server.Router` listens, and has the routes, the limits and the connections. `Router.Add` takes a `Server`, which is one device: a NetID and a port. A `Server` still works alone, as today. A second device with the same address is an error.
2. A request goes to the device with exactly the target address. If no device has the NetID, the answer is 0x7. If one has the NetID and none the port, it is 0x6. The router chooses no other device, and does not guess.
3. The routes are checked once, by the router, before anything looks at the target. A device behind a router has no routes of its own, so that nobody takes them for a protection: adding a server that has some is an error.
4. Handles and subscriptions belong to a connection and a device. A handle of one device means nothing to another. The numbers of symbol and notification handles count up for the whole connection, over all devices, and go on when a device is removed and added again. So a late write, release or sample with a handle from before cannot reach a symbol of the device that comes after it, until the 32-bit count has gone round. *(Made precise in the review of the implementation.)*
5. The limits of connections and memory hold for the router as a whole, so one device cannot take more than all may have.
6. `Router.Remove` ends the subscriptions at a device. Requests after it get 0x6.
7. The router does not answer on port 1 and assigns no ports: we have no specification of what it would have to say.

### Forwarding to other machines

8. v0.11.0 forwards nothing. A forwarding router lets a client reach devices that never gave it a route, with the rights of the gateway. That needs its own decision on who may reach what.

### Registration with a local TwinCAT router

9. v0.11.0 does not have it. Its wire format is not specified, and what other clients send contradicts the field that Beckhoff describes as reserved. It stays an open gap until there is a specification, or an experiment with a TwinCAT router and a record of its own.

### A session that reconnects

10. A `client.Client` stays what it is: one connection, which ends. `client.Session` is new. It makes one client after the other for one address, never two at a time (ADR 0002). Each one is a generation.
11. `Session.Client` returns the client of now, or an error that matches `ErrNotSent` while there is none. It does not wait, so a request fails at once, as Beckhoff's client does. `Session.WaitClient` waits, until its context ends.
12. **The session repeats nothing**, neither a change nor a read. A request in flight ends with "outcome unknown", as today. Handles belong to their client and end with it.
13. After a loss it waits, and doubles the wait after each failed attempt: from 1 s to 30 s, both options, with a random part. A TCP connection is not enough to end the waiting, because a device without a route for the client accepts and then closes: the wait starts again at its smallest value only after a valid answer. Before the first connection, `Dial` reports the error and nothing is retried. A connection on which nothing was answered is given up, too: when the request timeout has passed since the first request was sent as a whole. A request that still waits to be written does not start that time, a caller that gives up does not end it, and an answer that comes too late for its caller counts as one. *(Added during the implementation: the .NET server now and then accepts a connection and never answers on it, which TCP does not show.)*
14. `Session.Subscribe` takes a device and a **name**, not an address. After each connection it resolves the name again and subscribes. Only a name stays correct after a download.
15. **A gap is never silent.** The handler gets an event before the first sample of a new generation: that samples may be missing, since when, and why. The first sample after it is the current value, not a change.
16. When the type or the size of the symbol is no longer the same, that subscription ends with an error that matches `ErrStaleTypes`. It does not deliver bytes that mean something else. For a type that is not elementary, the session compares the definition: the entry of the type and of every type in it, with names, offsets, sizes and attributes. An equal revision proves nothing, because without the counters of TwinCAT 3 it is one byte. When the device does not describe a type completely, the subscription ends as well. That holds for every type that has a name of its own, also for an enumeration or an alias that is stored as a number: the data type ID says how a value is stored, not what it means. *(Made precise in the review of the implementation.)* A name that is no longer there ends it as well.
17. A device can stop and start while the connection stays. A notification without data therefore also starts step 14 for that subscription, with the event. The old handles are not released: the device said that they are gone, and may have given their numbers to others.
18. When the device refuses a subscription for another reason, such as 0x6 while the PLC restarts, the session tries that one again with the wait of point 13. A subscription changes nothing in the PLC program.
19. An old subscription may still exist at the device. Its samples are counted and dropped, as today: they match no handle of the new client.

## Consequences

- An application that only reads and subscribes needs no code for a lost connection. One that writes still has to decide itself what "outcome unknown" means for it.
- A gateway can show several PLCs behind one address. It cannot reach through to real ones with this.
- On a PC with TwinCAT, a program still needs a machine or an address of its own.
- Points 14 to 18 are built on what Beckhoff writes about a stopped system. None of it has been seen with a TwinCAT device. The experiments are D2 and D3 of [GAP-ANALYSIS.md](../GAP-ANALYSIS.md), and does not hold up the release.

## Tests

- Router: two devices with one NetID and two ports, two NetIDs, 0x6 and 0x7, handles of the other device and of the device that was there before, limits shared by all, removing a device with subscriptions. With the clients of ads-interop: AdsLib, ads-rs, ads-client, pyads, PLC4X and .NET, each against two ports.
- Session: loss while a write is in flight, which must arrive at most once. Loss during the subscribe. A symbol that changed its type, also only inside a structure and with the same revision, or is gone. A device that accepts and closes, or stays silent. A writer that is held up, with requests at the same time. The end of the session during each of these, without a goroutine left. With virtual time.
- With the .NET server, which keeps the subscriptions of a closed connection: no sample of the old one arrives as one of the new.

## Alternatives

- **Reconnecting inside `Client`.** Handles would silently change their meaning between two calls, and each method would have to say for which generation it speaks.
- **Restoring handles.** A handle stands for a symbol of one PLC program. After a download the same name can be another type.
- **Repeating reads.** ADR 0002: a read by index group can have an effect.
- **Several listeners, one for each device.** TwinCAT has one port for all, and other clients connect to 48898 only.
- **Registration as an option, marked as observed.** Possible under our rules. It would be the first feature whose frames contradict a published field, so the evidence should come from TwinCAT and not from other clients.
