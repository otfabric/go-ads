# ADS protocol primer

A short introduction for readers who are new to ADS and want to use `go-ads`. It explains the words this module uses. The exact wire format and its sources are in [docs/STANDARDS.md](docs/STANDARDS.md).

## Table of contents

- [What ADS is](#what-ads-is)
- [Addresses: NetID and port](#addresses-netid-and-port)
- [Routes](#routes)
- [What is in a packet](#what-is-in-a-packet)
- [The nine commands](#the-nine-commands)
- [Memory and symbols](#memory-and-symbols)
- [Data types](#data-types)
- [Several values at once](#several-values-at-once)
- [Notifications](#notifications)
- [Methods](#methods)
- [When the program changes](#when-the-program-changes)
- [Security](#security)
- [Words](#words)
- [What to read next](#what-to-read-next)

## What ADS is

TwinCAT is Beckhoff's automation software: it turns an industrial PC into a PLC. **ADS** (Automation Device Specification) is how programs talk to it, and how its parts talk to each other. A dashboard that shows a temperature, or a script that changes a setpoint, can do so over ADS.

TwinCAT treats each of its parts as a device of its own: a PLC runtime, motion control, the system service. Beckhoff calls this the [ADS device concept](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/116158859.html). A program that offers something is a **server**, and one that asks is a **client**. A **message router** on every TwinCAT machine passes the messages between them, also to other machines.

**AMS** is the envelope and ADS the letter: the AMS header says who sends to whom, and the ADS part says what is asked.

Typical work with ADS:

1. Give the device a route to you, once.
2. Connect, and address the PLC runtime.
3. Read and write variables by name.
4. Subscribe to the variables that you want to follow.

## Addresses: NetID and port

An address has two parts, written together as `192.0.2.10.1.1:851`.

| Part | Example | Says |
|---|---|---|
| AMS NetID | `192.0.2.10.1.1` | Which machine. Six numbers |
| AMS port | `851` | Which part of it |

**A NetID is not an IP address**, although it often looks like one with `.1.1` behind it. It is a name that is configured on the machine, and [usually has no relation to the IP address](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/115847307.html). When a machine gets another IP address, its NetID can stay the same.

**An AMS port is not a TCP port.** These are common ([the whole list](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/116159883.html)):

| AMS port | Device |
|---|---|
| 851, 852, 853 | The first, second and third PLC runtime of TwinCAT 3 |
| 801, 811, 821 | The same for TwinCAT 2 |
| 10000 | The system service |

So a client needs three things: the IP address to connect to, the NetID of the machine, and the AMS port of the part. It has an address of its own as well, because the answer has to go somewhere.

## Routes

The router has a table of **routes**: which NetID is at which IP address. It has to know yours, or your requests are not answered. **This is the usual reason why a first attempt fails**: the TCP connection opens, and then nothing comes back.

Add the route on the device, with your NetID and your IP address. This module uses your local IPv4 address followed by `.1.1` as your NetID, unless you set another one with `client.WithLocalAddr`. Package `discovery` can find devices and ask them to add a route, but that sends the password of the device in clear: read [SECURITY.md](SECURITY.md) first.

## What is in a packet

```text
TCP, port 48898
  └─ AMS/TCP header    6 bytes    length of what follows
       └─ AMS header   32 bytes   target, source, command, error code, invoke ID
            └─ ADS data           what the command needs
```

All numbers are little endian. The **invoke ID** is chosen by the client and comes back in the answer, so a client can have many requests open at once and still tell the answers apart. Sources: [packet](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/115845259.html), [AMS header](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/115847307.html).

| Layer | Package |
|---|---|
| Connections and AMS/TCP frames | `internal/transport` |
| Addresses and the AMS header | `ams` |
| ADS commands, symbols and types | `adscodec` |
| A client, a simulated device | `client`, `server` |
| Finding devices, over UDP port 48899 | `discovery` |

## The nine commands

| Command | Does |
|---|---|
| ReadDeviceInfo | Name and version of the device |
| Read | Reads bytes |
| Write | Writes bytes |
| ReadState | Is the device running, stopped, … |
| WriteControl | Changes that state |
| AddDeviceNotification | Subscribes to a value |
| DeleteDeviceNotification | Ends the subscription |
| DeviceNotification | New values, sent by the device without a request |
| ReadWrite | Writes bytes and reads the answer to them, in one step |

That is the whole list. Everything below is one of these commands with a special address.

An answer has a **return code**. 0 is a success, and [Beckhoff lists the others](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/374277003.html). [ERRORS.md](ERRORS.md) tells how they reach your program.

## Memory and symbols

Read and Write know no names. They take two numbers: the **index group**, which is a kind of data, and the **index offset**, which is a place in it.

People use names, such as `Main.counter`. A PLC variable that can be reached by its name is a **symbol**. For a value by name, the client uses [three special index groups](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/117463563.html):

```text
1. ReadWrite  group 0xF003             "Main.counter"  →  handle, a number for this name
2. Read       group 0xF005, offset = the handle        →  the bytes of the value
3. Write      group 0xF006             the handle      →  the device forgets the handle
```

`ReadValue` does this for you. A program that reads the same symbol again and again keeps the handle: that is what `Open` and `OpenTyped` are for.

A device can also list its symbols, with their types and sizes. `Device.Symbols` reads that list.

## Data types

ADS carries bytes, and the type of the symbol tells what they mean. The types are those of PLC programs:

| PLC type | Bytes | Is |
|---|---|---|
| `BOOL` | 1 | True or false |
| `INT`, `DINT`, `LINT` | 2, 4, 8 | Whole numbers |
| `UINT`, `UDINT`, `ULINT` | 2, 4, 8 | Whole numbers from 0 |
| `REAL`, `LREAL` | 4, 8 | Floating-point numbers |
| `STRING(80)` | 81 | Text, with a zero byte at the end |

A program also declares structures, arrays and enumerations. The device describes them in a table, which `Device.Types` reads. With that table, `OpenTyped` gives a structure as a `map[string]any` and an array as a `[]any`.

## Several values at once

A **sum command** puts up to 500 reads or writes into one request. That saves time on the network, but it is not a transaction: each item has its own return code, and one that fails does not undo the others.

## Notifications

A client need not ask for a value over and over. With a **notification**, the device looks at the value itself, for example every 100 ms, and sends it when it changed. A value that changes twice between two looks gives one message.

## Methods

A PLC program can offer a method of a function block for calls from outside, with the attribute [`TcRpcEnable`](https://infosys.beckhoff.com/content/1033/tc3_plc_intro/7145472907.html). A call passes inputs and gives back results in one request. It is experimental here: Beckhoff does not publish the layout of the data. Never just repeat a call without an answer, because the method may have run. [ERRORS.md](ERRORS.md#method-calls) has the details.

## When the program changes

An engineer can load a changed program while the PLC runs: an **online change**. A handle can become invalid then, and a structure can get another layout. Bytes that were right a minute ago can end up in the wrong variable.

Handles from `OpenTyped` look for such a change before each read and write, and fail with `ErrStaleTypes` when they find one. This is best effort and not a guarantee: [LIMITATIONS.md](LIMITATIONS.md#behaviour-to-know-about) says what can go unnoticed.

## Security

Plain ADS has **no encryption and no authentication**. A route is a table entry, not a login. Whoever reaches the device with a NetID and IP address that it knows can read and write, and a write can move a machine. Keep ADS on a protected network, never on the internet, and try things out on the server of this module first.

Beckhoff also has Secure ADS, over TLS. This module does not implement it yet.

## Words

| Word | Meaning |
|---|---|
| ADS | The commands and what they mean |
| AMS | Addresses, header and routing |
| Handle | A number that a device gives for a name |
| Index group, index offset | The address of data in a device |
| Invoke ID | The number that joins an answer to its request |
| NetID | The name of a machine: six numbers |
| Notification | A value that the device sends by itself |
| Online change | A new program without stopping the PLC |
| Route | An entry in a device's table: this NetID is at this IP address |
| Runtime | The part of TwinCAT that runs a PLC program |
| Symbol | A variable with a name, a type and an address |

## What to read next

| Document | For |
|---|---|
| [README.md](README.md) | Installation and a first example |
| [e2e/example_test.go](e2e/example_test.go) | A complete program that needs no device |
| [adsctl](https://github.com/otfabric/adsctl) | Trying ADS on the command line, also with a simulated device |
| [API.md](API.md) | What the packages offer |
| [LIMITATIONS.md](LIMITATIONS.md) | What is missing or unverified. No TwinCAT device was tested yet |
| [docs/STANDARDS.md](docs/STANDARDS.md) | The wire format and its sources |
| [Beckhoff: ADS Basics](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/index.html) | The manual |
