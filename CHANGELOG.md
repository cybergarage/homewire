# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **The Matter bridge** (`homewire serve -bridge`, or `HOMEWIRE_BRIDGE=true`; off by default): a Matter node of its own on UDP 5540, an Aggregator on endpoint 1, which Google Home, Alexa and other ecosystems add to show the hub's devices. It keeps its fabrics and a setup code, made at its first start and never logged, in `bridge/` of the data directory, apart from the hub's fabric. `GET /api/v1/bridge` reports it, with the codes which add it. The devices to show are chosen in a later change.
- The bridge shows a device of the hub as it is: a Bridged Node under the Aggregator, with the device's Bridged Device Basic Information (its own UniqueID, vendor and product names, serial number) and the device types, server clusters, features, attributes and accepted commands of its endpoints; a device of several endpoints, such as a power strip, as endpoints under a Bridged Node of its own. The values follow the hub's reports. Groups, Scenes Management and Binding are not shown, as their state is each fabric's. A device keeps its endpoint numbers across restarts and when hidden and shown again (`bridge/devices.json`); a device removed from the hub is forgotten.
- The bridge relays the commands and the writes the ecosystems send to the devices it shows, over the hub's sessions, and answers with what the device answered: its status, or its response command whole. It waits 1.5 s for the device, and answers FAILURE when the device is late. A device is unreachable for the ecosystems (Reachable, with ReachableChanged) while the hub has it offline, or after three relays in a row failed, until one succeeds.
- The hub subscribes to the events of its devices too, and tells the new ones, such as a switch's press, with an `events` event over `GET /api/v1/events`. The bridge relays them to the ecosystems on the device's bridged endpoint, so a button shown through it can start their automations; an event which belongs to the hub's fabric is not.
- The web UI has a **Matter bridge** panel, with the QR code and the setup code which add it, the apps which added it (Google Home, Amazon Alexa, Apple Home, SmartThings by name) and a button to remove one, and **Add to another app…**, which opens the pairing window for 15 minutes; each device card has **Show through the Matter bridge**, off by default. The API has `PUT /nodes/{id}/bridge`, `POST`/`DELETE /bridge/window` and `DELETE /bridge/ecosystems/{index}`, and `GET /bridge` lists the ecosystems and the devices shown. `homewire status` tells the state of the bridge, without its codes.

### Changed

- homewire builds on the go-matter of the coming v1.1 (its main branch, until it is released).

- The README tells the requirements (OS, CPU, Bluetooth, network, devices, browser) and, apart, what was verified; the install steps download with `curl -f`, which fails instead of saving an error page as the package.

## [1.0.1] - 2026-11-23

Fixes found on a Raspberry Pi 400 with Raspberry Pi OS (64-bit): BlueZ is installed with the hub, and a hub without Bluetooth, or a user not signed in again after joining the group `homewire`, is told what to do. Also a new README, with a logo and notices.

### Fixed

- A device not found because Bluetooth is unavailable on the hub's host (its adapter missing, powered off or blocked by rfkill) fails with `bluetooth_unavailable`, and the web UI tells how to unblock it, instead of only "not found".
- The package depends on BlueZ instead of recommending it: on the Raspberry Pi OS tested, BlueZ was not installed with the hub, which then had no Bluetooth, and its user was not added to the group `bluetooth`.
- A user who is in the group `homewire`, from a session started before joining it, is told to sign out and in again (or `newgrp homewire`), instead of being told to join the group again.
- `sudo homewire open` prints the link instead of starting a browser as root, which browsers refuse, often silently; `homewire open` without sudo opens it.

### Changed

- Uses go-matter v1.0.1.
- The README names the hosts it was verified on: Ubuntu 26.04 on an Intel PC, and Raspberry Pi OS (64-bit) of 2026-10-06 on a Raspberry Pi 400; and tells how to unblock Bluetooth on a Raspberry Pi.
- Compatibility, certification and trademark notices in the README, and `THIRD_PARTY_NOTICES.md`, also installed in `/usr/share/doc/homewire`, for the third-party software the executable includes.
- The README is a short landing page: features, install from the release with `curl`, use and the documentation. The details moved, unchanged, to `docs/`: usage, commands and options, access control, the API and development.

## [1.0.0] - 2026-11-22

The first stable release, with go-matter v1.0.0: a Matter hub which adds devices over Bluetooth or the network, controls lights, and shares its devices with Google Home, Amazon Alexa and other apps (multi-admin, verified with Google Home). Distributed as .deb packages for amd64 and arm64.

### Added

- **Sharing a device with another app or hub** (Matter multi-admin). **Share with another app…** on a device's card opens a pairing window on the device for 10 minutes, with a QR code and an 11-digit setup code, for Google Home, Amazon Alexa, Apple Home or SmartThings to add the device as well; the hub stays in control. `POST` and `DELETE /api/v1/nodes/{id}/share`. The codes are neither logged nor kept.
- **Adding a device another app shares**, with that app's setup code, over the network.
- **The stages of Add device.** The dialog shows where a commissioning is (discovering, connecting, PASE, attestation, credentials, network, operational discovery, CASE), and where one failed.
- **Why a device could not join Wi-Fi.** A commissioning which fails because the device could not join the network ends with `wifi_failed`, and the reason the device gave, such as a wrong password or a network it does not find, is shown in plain words.
- **An icon, and a launcher in the desktop's applications.** The package installs `homewire.desktop` and the icon in every size; the launcher runs `homewire open -notify`, which tells a failure with a desktop notification. The web UI's header and the browser tab show the icon.
- Screenshots of the web UI in the README.
- The README tells what to do with a device which does not get back on the Wi-Fi network after it drops.

### Changed

- Uses go-matter v1.0.0, with the security updates of go-ble v0.9.3 and go-mdns v1.0.1. The requests to a node take the context of the HTTP request.
- After a device is removed, the hub says that a device another app still has is added again with that app's code, without a reset.
- The snapshot version of a package build is a semver pre-release (`0.9.1-dev.<commit>`); the .deb still sorts it before the release.

### Fixed

- A brightness or color temperature slider no longer jumps back to a value in between while a slow light gets to the new one.
- `homewire status`, `open` and `token` find the data directory of the running service before an idle one of the user's own, and tell how to be given access to the service's (`sudo adduser $USER homewire`).
- Devices which need longer to be found, or which advertise a wrong address right after joining the network, are commissioned (go-matter v0.9.6 and v0.9.7).

## [0.9.0] - 2026-11-15

The first release: a Matter hub with a fabric of its own, a web UI and an HTTP API.

### Added

- A daemon and an embedded Svelte web UI, with access control by a token and browser sessions which are kept across restarts.
- A fabric of the hub's own; the hub connects to each node of it at start and follows its state by subscription, and reconnects to a node it loses.
- The API of the nodes and their state, and live updates over Server-Sent Events; the device list in the web UI.
- Control: on/off, brightness, white color temperature and color, from the web UI and over the API.
- Adding a device with its setup code, over Bluetooth (with the Wi-Fi network to join) or the network; a device which needs a factory reset to be added is told at once.
- Removing a device: it leaves the hub's fabric, or, when it cannot, the hub forgets it.
- `homewire serve`, `open`, `status` and `token`.
- A .deb package for amd64 and arm64 with a hardened systemd service, running as the user `homewire`, with its data in `/var/lib/homewire`.

[Unreleased]: https://github.com/cybergarage/homewire/compare/v1.0.1...HEAD
[1.0.1]: https://github.com/cybergarage/homewire/compare/v1.0.0...v1.0.1
[1.0.0]: https://github.com/cybergarage/homewire/compare/v0.9.0...v1.0.0
[0.9.0]: https://github.com/cybergarage/homewire/releases/tag/v0.9.0
