# Private network pilot, 16 December 2026

Base `6616484ce408c454a205f5a3006b3a0b12945742` on `private-network`, excluding Quick Panel commit `bc6b710e`. See [build and test instructions](../../plugins/privatenetwork/README.md) and [identity and trust](../architecture/identity-and-trust.md#private-network-desktop-pilot).

## Evidence

The final [pilot](../../plugins/privatenetwork/pilot_test.go) passed between Windows x64 and macOS ARM64 over the existing IPv4 tunnel with Go 1.27.4. Each side created a temporary Engine data directory and launched a separate native plugin process. The sole assembled backend was `private.network`. Relay, LAN Direct and introductions were disabled. The Engine's rendezvous URL pointed at a closed loopback port. The test compared both fingerprints and used the normal approval request with exact device and binding revisions.

| Case | Result |
| --- | --- |
| Full ticket, pending device and binding | Both approvals required. Neither side queued a pending send. |
| Reuse of the same invitation | Rejected. |
| Text, PNG and binary file, each sent both ways | Both Engines reported remote receipt and the test read the expected bytes back. |
| Both Engines and plugin children closed and reopened | New text crossed in both directions without another ticket. |
| Selected address hidden in the test children | No ticket export and no queued send on either side. |
| Normal children restored under unchanged configuration | Fresh text crossed both ways with the existing pairing. |
| Device unpaired on one side | No further send queued on either side. |

The loader check used the desktop manifest parser, compared the plugin specification and schema digest, extracted both archives, compared their executable hashes with the tested builds and checked the Windows binary format. No GitHub release was published or installed. The test exercised the Engine and child processes without a GUI, a system clipboard or the packaged daemon. It did not change host firewalls, switch off the actual VPN, distinguish direct Tailscale from Tailscale relay paths, establish physical network separation, or test IPv6 across machines. Expired tickets, network rule denial and revocation during an active transfer still need separate live checks.

The initial Windows outage fixture changed the configured address and lost the binding. That is the documented configuration change behavior. The corrected fixture changes only the local address available to the test child. The first Mac run failed at Engine initialization with the default temporary path. The next used a canonical directory under `/private/tmp`. An early cross-host run had no connection after approval around the time the Mac execution session ended. A detached launch also failed to establish the test channel. Two complete foreground runs passed, including the final builds. The earlier session loss was not independently attributed to a specific process or transport failure.

The final executable SHA-256 values are `700e3d26cf04f3609588169eba83d541be6197ac93ae354b1ac5b34615083b25` for Windows and `51457604b5a9bd10698cf9e4f5702f10d04bdff7913acae8f4dcee9bf851a905` for macOS.

The benchmark catalog did not cover this plugin. Three runs of 150 handshakes over an in-memory connection on Windows measured 0.831 to 0.850 ms per mutual TLS handshake, including key checks and exporter derivation. This excludes network latency, Engine verification and transfer time. Reproduce with `go test -run '^$' -bench '^BenchmarkTLSHandshake$' -benchtime=150x -count=3 ./plugins/privatenetwork`.

## What iOS needs

The transport package compiled from the nested bindings module for iOS ARM64 with CGO disabled. This verifies Go dependencies only. The installed iPhone app cannot use this route just because its desktops share a tailnet.

1. [Mobile assembly](../../bindings/mobile/engine.go) currently accepts a concrete Tailcat plugin, constructs it when absent and uses its diagnostics and relay setup. Add an explicit private configuration that builds only the private backend, uses the same implementation ID and wire format, and gates public services before startup. Store the transport key under the app's private instance directory. Desktop's process working directory is unsuitable on iOS.
2. Adapt the [in-process interfaces](../../plugin/serve_peer.go) to the same transport. Engine supplies authority and receiver callbacks and calls `PeerDispatcher.Send` with a `SendSource`. The external SDK currently supplies a `PeerHost` and `SendHost`. Preserve grants, streaming and revocation at that boundary. No downloaded executable is needed.
3. Join by full ticket with the selected backend. The existing mobile join request passes a backend ID. Mobile ticket export currently uses the default. Keep the desktop as listener and support a phone that only dials. A single session carries both directions. Test both device-ID orderings, simultaneous dials, route changes and duplicate session replacement. Do not forward through another desktop.
4. Verify source-interface binding on real iOS with Tailscale, including Wi-Fi and cellular transitions. Fail closed if the OS cannot enforce it. Coordinate app and extension ownership of the same instance. Test the foreground app, keyboard, share extension, suspension and resume. The Engine currently restricts [automatic catch-up](../../engine/internal/delivery/peer_backend.go) to built-in Tailcat. Any extension of that behavior needs separate contract review. A suspended phone cannot guarantee immediate delivery.
