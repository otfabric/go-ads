# Roadmap

Planned, not promised. The version numbers show the order.

| Release | Content |
|---|---|
| v0.1.0 | AMS/TCP, the ADS commands, client and server, notifications, reading and writing symbols |
| v0.2.0 | Discovery and routes (UDP 48899), complex data types, sum commands |
| v0.3.0 | AMS router, remote method calls, file access |
| v0.4.0 | ADS over MQTT, in a module of its own |
| v0.5.0 | Secure ADS, for the modes a real TwinCAT runtime confirms |

v0.1.0 is written and waits for the release of [ads-interop](https://github.com/otfabric/ads-interop), whose images the Interop workflow needs. Reconnection has no release yet: a client ends with its connection.

Out of scope: EtherCAT, TwinCAT engineering, and changes to licences or boot projects.
