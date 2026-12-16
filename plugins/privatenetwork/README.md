# Private network desktop pilot

`private.network` is an external Go sync plugin for Windows and macOS. Run the existing Tailscale client on each computer. Choose the local Tailscale IP and a stable TCP port above 1023. Allow traffic between those computers on the chosen ports under your existing network policy. No account, Tailscale API, DNS lookup or embedded VPN is involved in this plugin.

A private ticket introduces one pair of devices. Compare the fingerprints and approve both the device and the connection on each side. The devices can then send both ways through one connection. Repeat for each pair. The plugin never scans the network or forwards another device's clipboard.

## Build and package

Run these commands from the UniClipboard module root on each target machine, using the appropriate executable name.

```sh
go build -o private-network.exe ./plugins/privatenetwork/cmd/plugin
go build -o private-network ./plugins/privatenetwork/cmd/plugin
go test -race ./plugins/privatenetwork/...
```

With the Windows x64 and Apple Silicon executables together, run the following command with a new destination directory.

```sh
python plugins/privatenetwork/package.py private-network.exe private-network private-network-v1
```

This writes the release manifest, settings schema and two archives with pinned checksums. It does not publish or install them. The standard Go plugin installer requires a GitHub repository containing the manifest and schema with matching assets on its v1.0.0 release. The [desktop plugin contract](../../docs/contracts/plugin-contract.md) describes the installer. The pilot runs local binaries through the Engine's public `api.PluginProcess` with their SHA-256 digests and the exact `Peer.Spec()`. No installation lock needs manual editing.

## Profile settings

Use a new private profile on each side. Pass only `listen` in the plugin configuration, a string containing a literal Tailscale IPv4 address and port or a bracketed Tailscale IPv6 address and port. Choose the same IP family at both ends. The field is write-only. Keep it and the plugin instance directory out of shared settings. Changing a Go plugin's configuration invalidates the instance's bindings. Remove a stale binding deliberately and exchange a fresh private ticket after an address or key change.

For the desktop pilot, disable `builtin.tailcat` and every other sync backend, introductions, LAN Direct and Cloud Relay before startup. After restart, confirm `unic device backends --json` for that profile lists only `private.network`. Use the full ticket for that backend privately. Avoid terminal history and logs. The plugin refuses to issue public codes. It cannot prevent the host from initiating public lookup or one-off transfer commands. The pilot host invokes neither. Keep those features disabled in a future host-wide private mode.

[Route checks](route.go) require the chosen address on a live Windows Tailscale adapter or macOS point-to-point utun. The socket is bound to the address and constrained to that interface. The address range and interface do not cryptographically identify a VPN. [TLS key pins](keys.go) authenticate each transport key and the [identity exchange](handshake.go) binds the Engine's signed proof to the encrypted session. Tailscale itself can relay encrypted traffic under its own policy.

The plugin uses startup and Engine state updates, including network changes, to open the listener and dial approved endpoints. Suspension, sync disable and network generation changes close the current link. After a failed dial with no further state change, a new network notification or restart is needed. There is no idle probe or retry loop. New items flow after reconnect. Automatic catch-up is reserved for the built-in backend. The plugin streams bodies under the [external RPC limits](../../docs/contracts/sync-backend-contract.md) and honors Engine admission and send grants.

## Acceptance test

Build the opt-in test driver with `go test -c -o pilot ./plugins/privatenetwork` (use `pilot.exe` on Windows). Set `UNIC_PILOT_PLUGIN` to the native plugin executable, `UNIC_PILOT_IP` to the selected local tunnel address and `UNIC_PILOT_ROLE` to `local` for two temporary profiles on one Windows host. Run the driver with `-test.run '^TestPilot$' -test.v`. It never reads or writes the system clipboard.

For two hosts set roles `server` and `client`. Set `UNIC_PILOT_CONTROL` to a private directory on each side. Transfer a disposable 32-byte random file named `test.key` securely to both directories, mode 0600 on macOS. Put the server's numeric tunnel endpoint with port 49184 in the client's `target` file. Start the server then the client. The driver uses a separate mutually authenticated test channel for commands and the one-time ticket. It compares the two synthetic profiles' fingerprints before authorizing only those test identities. Clipboard content moves through the plugin ports 49182 and 49183. Remove the disposable files after the test.

The server accepts these commands individually. Each assertion runs once. A send queues an asynchronous operation. Give the transaction time to complete before the next assertion.

```text
pair
review
approve
send text1
verify
send png1
verify
send file1
verify
restart
send text2
verify
offline
blocked
restore
send text3
verify
revoke
blocked
end
```

The offline child hides the selected address inside the test binary only. Both hosts retain their actual Tailscale connections. See [the test record and iOS assessment](../../docs/exec/private-network-pilot.md).
