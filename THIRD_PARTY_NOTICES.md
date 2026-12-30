# Third-party notices

go-ads contains no third-party source code. The nested module [adsmqtt](adsmqtt/README.md) uses [Eclipse Paho for Go](https://github.com/eclipse-paho/paho.mqtt.golang) (EPL 2.0 or EDL 1.0), and with it gorilla/websocket (BSD-2-Clause), golang.org/x/net and golang.org/x/sync (BSD-3-Clause). The nested module [adsserial](adsserial/README.md) uses [go-serial](https://github.com/otfabric/go-serial) (MIT); a program with go-ads alone has none of them. The programs in [examples/metrics](examples/metrics/README.md) use the Go libraries of [Prometheus](https://github.com/prometheus/client_golang) and [OpenTelemetry](https://github.com/open-telemetry/opentelemetry-go) (both Apache License 2.0). They are a module of their own that is not released. It has the following material as test data, which is not part of a program that uses the library.

## Recorded traffic (testdata/captures)

[testdata/captures/README.md](testdata/captures/README.md) and `testdata/captures/manifest.json` have the exact files, revisions and checksums, and say what was changed.

- `testdata/captures/iti/`: the ten files of `pcaps/beckoff` in [ITI/ICS-Security-Tools](https://github.com/ITI/ICS-Security-Tools), revision bcb93ee, under the licence of that repository, [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Changed: renamed, reduced to the packets of ADS, and passwords, computer names and hardware addresses of the clients replaced.
- `testdata/captures/plc4x/`: two files of [Apache PLC4X](https://github.com/apache/plc4x), [Apache License 2.0](https://www.apache.org/licenses/LICENSE-2.0). Apache PLC4X, Copyright 2017-2026 The Apache Software Foundation. This product includes software developed at The Apache Software Foundation (http://www.apache.org/). Changed: renamed, and the hardware address of the client replaced.
- `testdata/captures/dsian/`: four files of [dsian.TwinCAT.Ads.Server.Mock](https://github.com/densogiaichned/dsian.TwinCAT.Ads.Server.Mock), revision 49e6089. Changed: renamed and converted to pcap.

  > MIT License
  >
  > Copyright (c) 2021-2022 densogiaichned
  >
  > Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:
  >
  > The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.
  >
  > THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.

## Other test data

Source and licence are next to the files:

- [adscodec/testdata/types](adscodec/testdata/types/README.md): symbol and type tables, of Apache PLC4X and recorded by this project
- [adscodec/testdata/beckhoff](adscodec/testdata/beckhoff/README.md): Beckhoff's `AdsDef.h`
- [tmc/testdata](tmc/testdata/README.md): `.tmc` files of public projects
