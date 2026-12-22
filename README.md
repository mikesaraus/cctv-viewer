# CCTV Viewer

[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
![Go 1.27](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)
![Preact + TypeScript](https://img.shields.io/badge/web-Preact%20%2B%20TypeScript-673AB8?logo=preact&logoColor=white)
![Runs on Linux, macOS and Docker](https://img.shields.io/badge/runs%20on-Linux%20%C2%B7%20macOS%20%C2%B7%20Docker-555)
![Cameras: Tapo and V380](https://img.shields.io/badge/cameras-Tapo%20%C2%B7%20V380-2ea44f)

Watch your Tapo and V380 Wi-Fi cameras live in any web browser on your own network: a camera grid, full screen with zoom, layouts, and an optional public view. No cloud account and no app per camera brand. It runs on a small Linux board (such as a Raspberry Pi or Orange Pi), a PC or a Mac, natively or in Docker.

<p align="center">
  <img src="docs/screenshots/grid.webp" alt="The camera grid: nine cameras in a 3×3 grid, eight live and one offline" width="100%">
</p>
<p align="center"><sub>The camera grid. All screenshots show test-pattern cameras, not real ones.</sub></p>

- **One page for all cameras.** A live grid of every camera with its status (Live, Waiting, Asleep, Offline…), on desktop, tablet and phone. It can be installed as an app (PWA).
- **Full screen.** Swipe or ←/→ to switch camera; double-tap or pinch to zoom to 400% and drag to look around; Tapo sound with volume; V380 dual-lens **Top / Bottom / Both**.
- **Layouts.** Named sets of cameras with their own order and grid size (All, 1, 2×2, 3×3, 4×4), arranged by drag and drop. Phones always show every camera, one per row.
- **Public view.** Share one layout at `/public` without the password: video only, with a limit on how many people watch at once. The signed-in grid shows how many are watching.
- **Managed in the browser.** Add, edit, switch off and reorder cameras, change the page password and the site name, all under **⋯ → Settings**. Changes apply with one button, restarting only what changed.
- **Kind to cameras.** Each camera has one connection, shared by every viewer, and only cameras on screen stream. Tapo logins are rate-limited (Tapo cameras lock their login after repeated attempts), and V380 cameras get a rest between logins.

## Screenshots

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/fullscreen.webp" alt="Full screen view of a dual-lens V380 camera zoomed to 150%, with the Top, Bottom and Both lens buttons"></td>
    <td width="50%"><img src="docs/screenshots/phone.webp" alt="Two phone screens: every camera one per row, and the View menu with a public layout"></td>
  </tr>
  <tr>
    <td><b>Full screen.</b> Zoom up to 400%, drag to look around, and pick the lens on a dual-lens V380.</td>
    <td><b>On a phone.</b> One camera per row, and the View menu to switch layouts.</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/editor.webp" alt="The layout editor: a layout named Back of the house with four cameras in a 2×2 grid"></td>
    <td><img src="docs/screenshots/public.webp" alt="The public view: four cameras in a 2×2 grid, with no menu or settings"></td>
  </tr>
  <tr>
    <td><b>Layouts.</b> Name a set of cameras, add them with a tap, drag them into place and pick a grid size.</td>
    <td><b>Public view.</b> One layout at <code>/public</code>, video only, without the password.</td>
  </tr>
  <tr>
    <td><img src="docs/screenshots/settings.webp" alt="Settings, Cameras tab: nine cameras with their status, on/off switches, Edit and Remove"></td>
    <td><img src="docs/screenshots/settings-layouts.webp" alt="Settings, Layouts tab: the Outside layout switched public, with a limit of 10 public viewers"></td>
  </tr>
  <tr>
    <td><b>Settings → Cameras.</b> Add, edit, switch off and reorder cameras in the browser.</td>
    <td><b>Settings → Layouts.</b> Choose the public layout and how many people may watch it at once.</td>
  </tr>
</table>

## How it works

```
 browser ──HTTP/WebSocket──▶ cctv-viewer (Go, port 8090)
                               │  page, login, settings, stream proxy
                               ├─▶ go2rtc (Tapo)  ──RTSP──▶ Tapo cameras
                               └─▶ go2rtc (V380)  ──▶ v380-run ──▶ V380Decoder ──▶ V380 cameras
```

`cctv-viewer` is a single Go program with the web page built in. It serves the page and the login, keeps the camera list, and passes video to the browser over a WebSocket (MSE). Behind it run two [go2rtc](https://github.com/AlexxIT/go2rtc) processes, one for Tapo cameras and one for V380 cameras, so changing a Tapo never reconnects a V380. V380 cameras are read with a patched [V380Decoder](https://github.com/PyanSofyan/V380Decoder). Only port 8090 listens on the network; go2rtc listens on 127.0.0.1 with WebRTC off.

## Install

See **[docs/install.md](docs/install.md)** for Docker and native installs. The short version, with Docker Compose on Linux:

```sh
git clone <this repository> cctv-viewer && cd cctv-viewer
# edit compose.yaml: -settings-from = your home network, e.g. 192.168.1.0/24
docker compose up -d --build
```

Or natively, as a service that starts at boot (Linux with systemd) or at login (macOS):

```sh
scripts/install-linux.sh --settings-from 192.168.1.0/24    # or scripts/install-macos.sh
```

Then open `http://<server address>:8090` from a device on that network and choose the page password.

## Cameras

| | Tapo | V380 |
|---|---|---|
| Connection | RTSP on port 554 | V380 LAN protocol on port 8800 |
| Login | The **Camera Account** set in the Tapo app (camera settings → Advanced settings → Camera Account) | The camera's device number and password |
| Video | H.264 (set the camera to H.264; H.265 Tapo streams are not supported) | H.265: needs a browser that plays HEVC (Safari; Chrome or Edge on most recent hardware). Others show "This browser can't play H.265" |
| Sound | Yes, one camera at a time | No |

Give every camera a fixed address (a DHCP reservation on your router).

**Tapo cameras lock their login** for a while after repeated or failed logins (RTSP 403). The gateway keeps one connection per camera and spaces out its logins. If a camera stays locked, restart it from the Tapo app.

**V380 cameras rest 30 s after a disconnect** before the next login, because a quick re-login can make them close their port. The tile shows "Waiting N s". Change it with `-v380-rest`.

**Battery V380 cameras sleep.** In adaptive power mode a solar or battery V380 ends a stream by itself and stops answering. Its tile then says **Asleep**: open the camera in the V380 app for a few seconds to wake it, and the gateway connects within about 15 s. The page can't wake it (the app does that through the V380 cloud). A V380 also often refuses the connection while the V380 app is viewing it.

## Using it

**First visit.** The page asks you to choose the page password (at least 8 characters). Until then anyone allowed to change settings could set it, so do this right after installing, from a network listed in `-settings-from` or on the server itself.

**Adding cameras.** Open **⋯ → Settings → Cameras → Add camera**: type, address, label and login (V380: also the device number). Saving stores the camera at once, but cameras keep running as before until you press **Apply now** in the bar at the bottom. Apply restarts each changed go2rtc once, so adding five cameras means one round of logins. **Undo all** goes back to what is running. A new label or a new order applies straight away.

**Grid and pages.** The grid-size control picks how many cameras fit on a page: All, 1, 4 (2×2), 9 (3×3) or 16 (4×4). Use ‹ ›, ←/→ or a swipe to change page; cameras on other pages are not connected. Each browser remembers its size. Phones (under 640 px wide) always show every camera, one per row.

**Order.** **⋯ → Arrange** (or the ⋮⋮ handles in Settings) sets the camera order for every device: drag, or select a camera and use the arrow keys. Saving an order reconnects nothing.

**Layouts.** Choose **View → New layout**, name it, tap cameras to add them, drag them into place, pick a grid size and **Save layout**. Show a layout and use **⋯ → Arrange** to change it, or press **Edit** next to it in **Settings → Layouts**, where you can also drag layouts into the order the View menu lists them. A camera that is switched off keeps its place in a layout.

**Public view.** In **Settings → Layouts**, switch **Public** on for one layout and it shows at `http://<server>:8090/public` without the password: video only (sound is dropped), only that layout's cameras, no settings. **Public viewers** (default 10) limits how many people watch at once; one more sees "Too many viewers – try again shortly" and retries by itself. **Anyone who can reach port 8090 can open `/public`**, so only switch it on if that's what you want; there is no secret link.

**Names.** **Settings → General** sets the site name (browser tab, headings, the installed app) and an optional **public view name** for `/public`. The grid shows the date and a 12-hour clock in the bottom-right corner.

**Full screen.** Tap a camera. Swipe or ←/→ switch camera, Esc goes back. Double-tap or double-click zooms to 200% at that spot; pinch, the mouse wheel, `+`/`−` or the on-screen buttons zoom from 100% to 400%, and while zoomed you drag the picture to look around. Buttons and the cursor hide after 10 s without the mouse.

**Updates.** After the server is updated and restarted, open pages reload themselves within a few seconds (in Settings and Arrange they ask first).

**Forgot the password?** Start the server once with `-reset-password`: it clears the password (cameras and layouts are kept) and the page offers first-time setup again. See [docs/install.md](docs/install.md#reset-the-page-password).

## Security

- The page password is stored as a hash. Camera logins are stored in `secrets.env`, readable only by the service's user (mode 600 in a mode 700 folder), and are masked in the log.
- Changing settings and first-time setup are only allowed from the server itself and the networks in `-settings-from` (default `192.168.0.0/24`). Other networks can sign in and watch, but not change anything.
- To share `/public` with a wider network (guests, a Wi-Fi hotspot) without showing them the rest, list your own networks in `-full-from`, e.g. `-full-from 192.168.1.0/24`. Visitors from anywhere else (and not on the server itself) get only `/public`: other pages send them there, and every other API call, including sign-in, answers 403. The default is no limit. Like `-settings-from`, it goes by the visitor's address as the server sees it, so behind a reverse proxy or NAT every visitor counts as the proxy.
- The page uses plain HTTP. Keep it on your local network, or put it behind a reverse proxy with HTTPS if you open it further.
- `/public` needs no password while a layout is public.

## Files

| File | What it holds |
|---|---|
| `cameras.conf` | the camera list, one camera per line (see [cameras.example.conf](cameras.example.conf)); written by Settings |
| `secrets.env` | the page password hash, the session key and the camera logins |
| `layouts.json` | layouts, their order and the public view settings |
| `site.json` | the site name and the public view name |

They live in `~/.config/cctv-viewer/` for a native install, or in the `/config` volume with Docker, and are created on first start. Back up that folder to keep your setup.

## Development

Needs Go 1.27 and Node.js 26 (the versions it is built and tested with).

```sh
scripts/fetch-go2rtc.sh darwin_arm64    # or darwin_amd64, linux_amd64, linux_arm64, linux_arm
scripts/fake-camera.sh &                 # a fake Tapo camera (needs ffmpeg with libx264)
scripts/run-mac.sh --dev                 # fake cameras on http://127.0.0.1:8091
go test ./...                            # gateway tests
(cd web && npm test)                     # page tests
```

`scripts/run-mac.sh --dev` runs with the cameras in `cameras.dev.conf` (a fake Tapo and a fake V380 decoder) on ports that don't clash with a real install. `scripts/run-mac.sh` without `--dev` runs a real install on a Mac.

The web page is Preact + TypeScript (`web/`), built by Vite and embedded into the Go binary. `web/src/vendor/video-rtc.js` is go2rtc's player, unchanged (MIT licence). `patches/v380/` holds our changes to V380Decoder, applied at build time to a pinned upstream commit: an idle timeout, the password from the environment instead of the command line, video-only output and a clean disconnect.

## License

[MIT](LICENSE). Builds also include third-party software under its own licenses: Go and npm packages, go2rtc and, with V380 support, the .NET runtime and the decoder's libraries. [THIRD-PARTY-NOTICES.md](THIRD-PARTY-NOTICES.md) lists them, with their license texts in [`licenses/`](licenses/). V380Decoder itself is not part of this repository: the build downloads it, and its upstream publishes no license.
