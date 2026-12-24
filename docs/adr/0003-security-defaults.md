# ADR 0003: Secure defaults for a protocol without security

- Status: Proposed
- Date: 2026-12-24

## Context

otfabric/engineering ADR-0010 wants the secure choice as the default, and one explicitly named option for anything else. What a specification itself defines without security needs no option.

Plain ADS has no encryption, and a device knows a client only by the AMS NetID and IP address it claims. That is the protocol, and most devices speak nothing else. Two things are worse than that:

- The UDP request that adds a route to a device carries a user name and password in clear, according to the open-source implementations. No published layout was found ([STANDARDS.md](../STANDARDS.md)).
- A server that listens on every interface lets anyone write to the application behind it.

## Decision

1. A plain ADS client needs no opt-in. The package documentation and SECURITY.md say what is missing.
2. Adding a route over UDP with a password needs an option whose name says that the password is sent in clear, for example `InsecureSendPasswordInClear()`. Without it the call returns an error and sends nothing.
3. A server listens on loopback unless the application gives an address.
4. A server answers only the AMS NetIDs the application lists, each with the IP address it may come from. Accepting any client is an explicitly named option. The documentation calls this a filter, not authentication.
5. A server is read-only for a symbol unless the application marks it writable. WriteControl is refused unless the application supplies a handler.
6. Passwords and values of symbols are not logged, at any level.

## Consequences

- The first server example needs a route, which is one more line than in other libraries.
- adsctl needs a flag for a route with a password, and says what it does.

## Alternatives

- **An opt-in for plain ADS as a whole.** Every user would set it, so it would warn no one.
- **No support for UDP routes.** Users would take another tool that sends the same password without a word.
