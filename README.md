# BliKVM Manager

BliKVM Manager is a local device directory for Pi 4B / CM4 (bcm2711), V4 (sun50i) and RV1126B. Install the [official package](https://github.com/blikvm/blikvm-apps/releases/tag/blikvm-manager-v0.1.0) from App Center on the managing device. It requires System 3.1.3 or later and BliKVM App 3.1.4-dev.2026122105 or later with standalone pages. App 3.1.3 cannot open Manager. Managed devices need no plugin.

[中文说明](README.zh-CN.md) · [License](LICENSE) · [Data handling](SECURITY.md)

## What it does

* Discover BliKVM announcements over IPv4 mDNS or add a private IPv4 address or advertised .local name with an optional HTTPS port.
* A device alias stays in Manager. Save LAN, mDNS, VPN (private or 100.64.0.0/10 IPv4) and public DNS entries with optional HTTPS ports. Choose a default network per browser or save a per-device selection in that browser. Changing the default clears individual selections. Checks start with the last successful address, then try remaining LAN, VPN, mDNS and public entries in order.
* Organize up to 100 entries by name, group and notes. Edit, search, export or import a directory. Imports append atomically after review. Duplicates and stale revisions are rejected.
* Check a saved endpoint only while the directory is viewed. Follow a direct HTTPS link to the target and sign in there. No target passwords, tokens, screenshots or remote control commands.
* Store the directory in local SQLite. Observations are shared across viewers and reset on restart. The embedded UI supports English and Simplified Chinese.

## How status works

The App Center host authenticates administrators. The controller listens on a private Unix socket. The browser requests a list about every 2.5 seconds while visible. Each request starts up to five due checks, without creating a permanent background poller. The nominal interval is 15 seconds per device, longer for large lists. After three failed rounds the address is unreachable and the interval increases to 30 seconds. Manual refresh makes entries due.

Online requires HTTPS GET `/api/v1/updates/liveness` to return HTTP 200 and a valid version and bootId within two seconds per address. Manager sends no credentials and follows no redirects. An absent or incompatible API can look offline. The status measures service availability from Manager, not HDMI or host power. The first failed check starts offline. After a success, three consecutive failed rounds are required to switch to offline.

## Build and test

Use Go 1.26 on Linux. The race detector requires a native C toolchain. Production builds use pure Go.

~~~sh
go mod download
go test -race ./...
go vet ./...
./build.sh
~~~

The build creates a new build/payload directory containing app.json, the static Linux ARM64 controller and license notices. Supported packaging targets are bcm2711, sun50i and rv1126b. Move an existing payload aside before rebuilding. A build target does not imply hardware certification.

To make a **local test package**, use the [public packaging tool](https://github.com/blikvm/blikvm-apps/tree/1fd296dd3cdddb2db433a32d8e1b49fa901a72d7). With that repository checked out alongside this one, run the following from this directory.

~~~sh
go run ../blikvm-apps/tools/package-app.go -payload build/payload -version 0.1.0-dev.6 -min-os 3.1.3 -out build/manager.tar.gz
~~~

The local tool creates or reuses a publisher key outside the repository. Keep it private. Verify the package fingerprint before trusting a local publisher. The restricted local app sandbox isolates networking. LAN access on current local builds requires full access, which can run code as root. Only grant it to code you have reviewed. The manifest version floor alone does not guarantee a Manager-compatible host.

## Host contract

The host supplies absolute BLIKVM_EXTENSION_STATE and BLIKVM_EXTENSION_RUN directories. The controller implements serve, status, config, connect and disconnect. The host starts and stops serve. It must protect both directories, authorize every call, and never expose the socket directly on the network.

The signed app.json declares a standalone index.html. Open it from App Center or at `/apps/blikvm-manager/` on hosts with standalone support. A local installation can also use its unique installed ID. The sandbox receives a MessagePort via `blikvm-app-v1`. It sends `{type:"rpc", seq, body:{action, directory}}` and receives `{seq, result}`. Only the JSON body is relayed to POST /rpc on ui.sock in the runtime directory. Preferences use `{type:"preferences", value}` and are scoped to the installed ID. The host supplies theme colors and never forwards browser credentials to the controller.

| Action | Input | Result |
| --- | --- | --- |
| list | none | directory and states |
| refresh | none | mark checks due and return the current snapshot |
| discover | none | candidates from a four-second local browse |
| save | directory with revision and devices | updated directory and states, or error |

## License

Original project code is licensed under GNU GPL version 3 only (SPDX GPL-3.0-only). Dependencies retain their own licenses. BliKVM names and logos identify the project. No trademark rights or endorsement are granted. The software license does not publish user directories or grant access to private data. When distributing binaries, provide corresponding source as required by the GPL.
