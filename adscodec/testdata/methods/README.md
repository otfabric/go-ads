# Method calls, encoded independently

`ads-interop_v0.4.0_calls.txt` is the output of `python3 scripts/fixture.py calls` of [ads-interop](https://github.com/otfabric/ads-interop) v0.4.0 (commit f0860429bd76d110d8b837d73286ec2619993bb5), byte for byte. That encoder is written in Python, from the published sizes of the IEC 61131-3 types, and shares no code with this module or with a library it is compared with.

Each line has a type, a method, the inputs and the result in hexadecimal; `-` stands for no bytes. The values are those of `fixtures/methods/fixture.json` there, which `TestMethodCodec` repeats. Do not edit the file: run the command again.
