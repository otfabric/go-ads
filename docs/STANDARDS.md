# Sources of the wire format

Every wire field is taken from a published Beckhoff page, or marked here as observed, with its source.

| Element | Source | Status |
|---|---|---|
| AMS NetID, AMS port, AMS header (32 bytes, little endian) | [TwinCAT ADS/AMS specification](https://infosys.beckhoff.com/content/1033/tcadscommon/12440276875.html) | Implemented in `ams` |
| AMS/TCP header, ADS commands | [TwinCAT ADS/AMS specification](https://infosys.beckhoff.com/content/1033/tcadscommon/12440276875.html), [BC9xx0 ADS protocol](https://infosys.beckhoff.com/content/1033/bc9xx0/2802214411.html) | Planned |
| Return codes | [ADS return codes](https://infosys.beckhoff.com/content/1033/tc3_ads_intro/374277003.html) | Planned |
| Discovery and routes (UDP 48899) | No published layout found. To be derived from open-source implementations and marked observed | Planned |
| ADS over MQTT | [ADS-over-MQTT manual](https://download.beckhoff.com/download/document/automation/twincat3/ADS-over-MQTT_en.pdf) | Planned |
| Secure ADS | [Secure ADS manual](https://download.beckhoff.com/download/document/automation/twincat3/Secure_ADS_EN.pdf) | Planned |

## Observed

Behaviour that differs from the published pages or is not in them, seen in runs of [ads-interop](https://github.com/otfabric/ads-interop).

| Behaviour | Seen with |
|---|---|
| The stream length of a notification leaves out the 4 bytes of the stamp count | Beckhoff.TwinCAT.Ads.SymbolicServer 8.0.123 |
| Subscriptions outlive their connection, and their samples go to the next connection from the same AMS address | the same |
| A read of 0xFFFFFFFF bytes is refused with 0x705 | the same |
| Sum commands and index group 0xF00C are refused with 0x701; 0xF00F works | the same |
