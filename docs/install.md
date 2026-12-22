# Installing CCTV Viewer

Two ways to run it:

- **[Docker](#docker)**: one image with everything inside. Easiest on Linux.
- **[Native](#native)**: the programs run as a service: systemd on Linux, a launchd agent on macOS. An install script does it all, or follow the steps by hand.

Either way you end up with one service on port 8090 and your settings in one folder. After installing, see [First start](#first-start).

## What you need

- A computer that stays on, on the same network as the cameras (or able to reach them): Linux on x86-64, 64-bit ARM or 32-bit ARMv7 (Raspberry Pi 2 and newer, Orange Pi One and similar), or macOS.
- Port 8090 free on it.
- Cameras with fixed addresses (DHCP reservations on your router), Tapo cameras set to H.264 with a Camera Account set in the Tapo app.
- The address range of the network you will manage it from, for `-settings-from`: for example `192.168.1.0/24` if your devices get addresses like `192.168.1.x`.

Memory: about 15 MB while nobody is watching; more for each camera streaming (each V380 camera runs its own decoder). The Docker setup caps it at 512 MB; change `mem_limit` in `compose.yaml` (or `MemoryMax` in the systemd unit) to suit your machine.

## Docker

### Linux with Docker Compose

You need Docker Engine with the Compose plugin.

```sh
git clone <this repository> cctv-viewer
cd cctv-viewer
```

Edit `compose.yaml` and set `-settings-from` to your network:

```yaml
    command: ["-settings-from", "192.168.1.0/24"]
```

Then build and start it:

```sh
docker compose up -d --build
docker compose logs -f        # Ctrl-C to stop following the log
```

`compose.yaml` uses host networking, so the app sees each visitor's real address (that decides who may change settings) and reaches your cameras directly. Settings are kept in the `config` volume.

Building compiles the page, the gateway and the V380 decoder, which takes a few minutes and a fair amount of memory. On a small board, build on another computer instead: see [Build for another machine](#build-for-another-machine).

**Update:** `git pull && docker compose up -d --build`. Open pages reload themselves.

**Stop / start:** `docker compose stop` / `docker compose start`. **Remove** (keeps your settings): `docker compose down`; add `-v` to delete the settings too.

### Build for another machine

All compiling happens on the machine doing the build, so you can build an image for a Raspberry Pi or Orange Pi on a PC or Mac in a few minutes, then copy it over:

```sh
# on the PC (needs Docker with buildx, included in Docker Desktop):
docker buildx build --platform linux/arm/v7 -t cctv-viewer --load .   # linux/arm64 or linux/amd64 for other boards
docker save cctv-viewer | gzip > cctv-viewer.tar.gz
scp cctv-viewer.tar.gz compose.yaml user@board:cctv-viewer/

# on the board:
cd cctv-viewer
docker load < cctv-viewer.tar.gz
docker compose up -d --no-build
```

| Board | `--platform` |
|---|---|
| Raspberry Pi 2/3, Orange Pi One and other 32-bit ARMv7 systems | `linux/arm/v7` |
| Raspberry Pi 3/4/5 with a 64-bit OS, other 64-bit ARM | `linux/arm64` |
| PC, mini PC, NAS (x86-64) | `linux/amd64` |

Check what a board runs with `uname -m`: `armv7l` is `linux/arm/v7`, `aarch64` is `linux/arm64`, `x86_64` is `linux/amd64`.

### Without Compose

```sh
docker build -t cctv-viewer .
docker run -d --name cctv-viewer --restart unless-stopped --init \
  --network host -v cctv-config:/config \
  cctv-viewer -settings-from 192.168.1.0/24
```

Everything after the image name is passed to the app as flags (see [Flags](#flags)).

### Without V380 support

If you only have Tapo cameras, build a smaller image (about 60 MB instead of about 180 MB) without the .NET decoder:

```sh
docker build --build-arg V380=0 -t cctv-viewer .
```

### Docker Desktop (Mac, Windows)

Docker Desktop has no ordinary host networking, so in `compose.yaml` delete the `network_mode: host` line and add:

```yaml
    ports: ["8090:8090"]
```

The app then sees every visitor as one of Docker's own addresses (`172.17.0.1`, or an address in `192.168.65.0/24`), never the real one. So the only way to set it up and change settings is to allow those:

```yaml
    command: ["-settings-from", "172.17.0.0/16,192.168.65.0/24"]
```

That lets **anyone who can reach port 8090** change settings, so use Docker Desktop to try CCTV Viewer out, and for a permanent setup use Linux (in Docker or native) or a [native install on macOS](#macos). While trying it out you can publish the port on the computer only with `ports: ["127.0.0.1:8090:8090"]`.

### Settings folder

The image runs as user 65532 and keeps its files in `/config`, which must be mode 700 and owned by that user (the app refuses a folder others can read). A named volume, as in `compose.yaml`, is set up that way by itself. To use a folder on the host instead:

```sh
mkdir -m 700 cctv-config && sudo chown 65532:65532 cctv-config
# compose.yaml:  volumes: ["./cctv-config:/config"]
```

Back up a named volume:

```sh
docker run --rm -v cctv-viewer_config:/config -v "$PWD":/backup busybox \
  tar czf /backup/cctv-config.tgz -C /config .
```

(`cctv-viewer_config` is `<folder name>_config`; `docker volume ls` shows it.)

## Native

### Build

You need Go 1.27, Node.js 26, git and curl. Build on the machine that will run it, or on another one for it (the scripts cross-compile). The install scripts ([Linux](#with-the-install-script), [macOS](#macos)) run these steps themselves for whatever is missing, so with them you can skip this section.

```sh
git clone <this repository> cctv-viewer
cd cctv-viewer
scripts/build.sh <target>            # the gateway with the page built in
scripts/fetch-go2rtc.sh <platform>   # go2rtc v1.11.0, checked against a pinned checksum
scripts/build-v380.sh <rid>          # only if you have V380 cameras
```

| The machine that will run it | `build.sh` target | `fetch-go2rtc.sh` platform | `build-v380.sh` rid |
|---|---|---|---|
| this machine | (none) → `bin/cctv-viewer` | its own | its own |
| Linux x86-64 | `linux-amd64` | `linux_amd64` | `linux-x64` |
| Linux 64-bit ARM | `linux-arm64` | `linux_arm64` | `linux-arm64` |
| Linux 32-bit ARMv7 | `linux-arm` | `linux_arm` | `linux-arm` |
| Mac with Apple silicon | (none) | `darwin_arm64` | `osx-arm64` |
| Mac with Intel | (none) | `darwin_amd64` | `osx-x64` |

You get `bin/cctv-viewer[-<target>]`, `bin/go2rtc-<platform>/go2rtc` and `bin/v380-<rid>/` (the decoder and its files). `build-v380.sh` downloads V380Decoder at a pinned commit, applies `patches/v380/`, and installs a pinned .NET SDK into `build/dotnet` (nothing is installed system-wide); the decoder it builds needs no .NET on the machine that runs it.

### Linux with systemd

Two ways: [the install script](#with-the-install-script), which does all the steps below, or [by hand](#by-hand).

#### With the install script

On the machine that will run it, from the repository:

```sh
scripts/install-linux.sh --settings-from 192.168.1.0/24
```

It works out the machine's CPU, builds or downloads whatever is missing from `bin/` (as you, so it needs Go and Node.js for the gateway, git and curl for the rest), then asks for sudo and:

- adds a system user `cctv` whose home, `/var/lib/cctv-viewer`, holds the settings and the log;
- copies the programs to `/opt/cctv-viewer`;
- writes `/etc/systemd/system/cctv-viewer.service` (the same unit as below);
- enables the service at boot, starts it, waits for the page and prints its address.

Without `--settings-from` it suggests the machine's own network (and asks, when run in a terminal).

| Option | Default | |
|---|---|---|
| `--settings-from CIDRS` | the machine's network | networks that may change settings |
| `--full-from CIDRS` | `all` | networks that may use more than the public view; others get only `/public` (`all`: no limit) |
| `--port N` | `8090` | the page's port |
| `--memory SIZE` | `512M` | the memory cap for the whole service (`MemoryMax`) |
| `--no-v380` | V380 support on | install without the V380 decoder (Tapo cameras only) |
| `--build` | | rebuild the gateway and the decoder even if `bin/` has them |
| `--no-build` | | install the files in `bin/` as they are |

**Update:** `git pull`, then run `scripts/install-linux.sh` again. It rebuilds what changed, keeps your settings, and keeps the options of the last install (`--settings-from`, `--full-from`, `--port`, `--memory`, V380 support) unless you give them again.

**Remove:** `scripts/uninstall-linux.sh` stops and removes the service and `/opt/cctv-viewer`, and keeps the settings and the `cctv` user, so installing again picks up where you left off. `scripts/uninstall-linux.sh --purge` also deletes the settings, the log and the user (it asks first; `--yes` skips the question).

**On a small board** (a Raspberry Pi or Orange Pi with 1 GB of memory), build on a PC or Mac and copy only what the script needs:

```sh
# on the PC, for a 32-bit ARMv7 board (see the table above for other boards)
scripts/build.sh linux-arm
scripts/fetch-go2rtc.sh linux_arm
scripts/build-v380.sh linux-arm            # only with V380 cameras
tar czf cctv-viewer-linux-arm.tar.gz scripts LICENSE THIRD-PARTY-NOTICES.md licenses bin/cctv-viewer-linux-arm bin/go2rtc-linux_arm bin/v380-linux-arm
scp cctv-viewer-linux-arm.tar.gz user@board:

# on the board
mkdir cctv-viewer && tar xzf cctv-viewer-linux-arm.tar.gz -C cctv-viewer
cctv-viewer/scripts/install-linux.sh --settings-from 192.168.1.0/24
```

#### By hand

On the machine that will run it (example for a 32-bit ARM board; use your target's file names):

```sh
# a system user; its home holds the settings (~/.config/cctv-viewer) and the log (~/.cache/cctv-viewer)
sudo useradd --system --create-home --home-dir /var/lib/cctv-viewer --shell /usr/sbin/nologin cctv

sudo install -d /opt/cctv-viewer
sudo install -m 755 bin/cctv-viewer-linux-arm /opt/cctv-viewer/cctv-viewer
sudo install -m 755 bin/go2rtc-linux_arm/go2rtc /opt/cctv-viewer/go2rtc
sudo cp -R bin/v380-linux-arm /opt/cctv-viewer/v380      # only with V380 cameras
```

Create `/etc/systemd/system/cctv-viewer.service`, with your network in `-settings-from` (and without `-decoder …` if you have no V380 cameras):

```ini
[Unit]
Description=CCTV Viewer
After=network-online.target
Wants=network-online.target

[Service]
User=cctv
Group=cctv
ExecStart=/opt/cctv-viewer/cctv-viewer serve \
  -go2rtc /opt/cctv-viewer/go2rtc \
  -decoder /opt/cctv-viewer/v380/V380Decoder \
  -settings-from 192.168.1.0/24
Environment=DOTNET_SYSTEM_GLOBALIZATION_INVARIANT=1
Restart=on-failure
RestartSec=5
# stop the gateway first, so it can close the camera connections cleanly
KillMode=mixed
TimeoutStopSec=20
MemoryMax=512M
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
ReadWritePaths=/var/lib/cctv-viewer
PrivateTmp=yes

[Install]
WantedBy=multi-user.target
```

Start it, and start it at boot:

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now cctv-viewer
journalctl -u cctv-viewer -f        # the log (also in /var/lib/cctv-viewer/.cache/cctv-viewer/cctv-viewer.log)
```

**Update:** build again, copy the new files over the old ones, `sudo systemctl restart cctv-viewer`.

### macOS

To run it in the background, starting when you log in (a launchd agent; no sudo needed):

```sh
scripts/install-macos.sh --settings-from 192.168.1.0/24
```

Like the Linux script, it builds or downloads what is missing from `bin/`, then copies the programs to `~/.local/share/cctv-viewer`, writes `~/Library/LaunchAgents/local.cctv-viewer.plist`, starts it and prints the address. It takes `--settings-from`, `--full-from`, `--port`, `--no-v380`, `--build` and `--no-build` as above, plus `--config-dir DIR` for a settings folder other than `~/.config/cctv-viewer`. Other `cctv-viewer serve` flags go after `--`. Run it again after `git pull` to update; it keeps the last install's options. `scripts/uninstall-macos.sh` removes it and keeps the settings (`--purge` deletes them too).

The agent runs only while you are logged in. The first time, macOS may ask whether `cctv-viewer` may accept incoming connections and find devices on your local network: allow both, or other devices can't open the page and the cameras stay offline. (System Settings → Network → Firewall, and Privacy & Security → Local Network.)

To run it in a terminal instead: on a Mac with Apple silicon, `scripts/run-mac.sh` builds the gateway and runs it with `bin/go2rtc-darwin_arm64/go2rtc` and `bin/v380-osx-arm64/V380Decoder`. It uses the default `-settings-from` (`192.168.0.0/24`); if your network is different, run the command yourself:

```sh
bin/cctv-viewer serve -go2rtc bin/go2rtc-darwin_arm64/go2rtc \
  -decoder bin/v380-osx-arm64/V380Decoder -settings-from 192.168.1.0/24
```

Settings go to `~/.config/cctv-viewer/`, the log to `~/Library/Caches/cctv-viewer/cctv-viewer.log`. macOS asks once whether to allow incoming connections; allow it, or other devices can't open the page. Don't run it in a terminal while the installed agent is running: both want port 8090.

The programs must sit in a folder whose path has no spaces (go2rtc starts them from a command line split on spaces), so not under `Application Support`.

### Windows

There is no native Windows version: the app relies on Unix file permissions to keep the camera passwords private. To try it on a Windows PC, use [Docker Desktop](#docker-desktop-mac-windows). For everyday use, run it on a small Linux machine on your network; a Raspberry Pi is plenty.

## First start

1. Open `http://<server address>:8090` from a device on a network in `-settings-from` (or on the server itself).
2. Choose the page password (at least 8 characters). Do this straight away: until it is set, the first person allowed to change settings sets it.
3. Open **⋯ → Settings → Cameras → Add camera** for each camera, then press **Apply now**.

## Flags

`cctv-viewer serve` takes these flags (the Docker image sets the file locations itself; add the others after the image name or in `command:`):

| Flag | Default | What it does |
|---|---|---|
| `-settings-from` | `192.168.0.0/24` | networks (comma-separated CIDRs) that may change settings and run first-time setup; the server itself always may |
| `-listen` | `:8090` | the address and port of the page |
| `-go2rtc` | (required) | the go2rtc program |
| `-decoder` | (needed for V380) | the V380Decoder program |
| `-config` | `~/.config/cctv-viewer/cameras.conf` | the camera list; `secrets.env`, `layouts.json` and `site.json` default to the same folder |
| `-secrets`, `-layouts`, `-site` | next to the camera list | those files elsewhere |
| `-run-dir` | `~/.cache/cctv-viewer` (macOS: `~/Library/Caches/cctv-viewer`) | the generated go2rtc configs and the log |
| `-log-file` | `<run dir>/cctv-viewer.log` | a copy of the log (mode 600, rotated at 5 MB); `-` for none |
| `-v380-rest` | `30s` | how long a V380 rests after a disconnect before the next login |
| `-go2rtc-api`, `-go2rtc-rtsp`, `-go2rtc-v380-api` | `127.0.0.1:1984`, `127.0.0.1:8554`, `127.0.0.1:1985` | go2rtc's local ports, if those are taken |
| `-reset-password` | | clear the page password (see below) |

Earlier versions kept `secrets.env` in `~/.config/cctv-viewer` even with `-config` elsewhere (as `install-macos.sh --config-dir` does). Such an install now refuses to start, and says how to fix it: move `secrets.env` next to the camera list, or pass `-secrets` with its old path.

## Reset the page password

Start the server once with `-reset-password`. It clears the password, keeps cameras and layouts, and keeps running; the page offers first-time setup again. Then stop it and start it normally.

```sh
# native (systemd)
sudo systemctl stop cctv-viewer
sudo -u cctv /opt/cctv-viewer/cctv-viewer serve -go2rtc /opt/cctv-viewer/go2rtc -reset-password
# Ctrl-C once it has started, then:
sudo systemctl start cctv-viewer

# Docker Compose (repeat your -settings-from)
docker compose stop
docker compose run --rm cctv-viewer -settings-from 192.168.1.0/24 -reset-password
# Ctrl-C once it has started, then:
docker compose up -d
```

## Troubleshooting

- **Settings are read-only, or setup says it isn't allowed here.** You are on a network that isn't in `-settings-from`. Add it, or use a device on the allowed network. With Docker Desktop, see [above](#docker-desktop-mac-windows).
- **A Tapo camera shows "Login rejected" or stays "Waiting".** Check the Camera Account in Settings. After repeated failed logins Tapo cameras lock for a while; restart the camera from the Tapo app.
- **A V380 shows "Asleep".** Battery V380 cameras sleep; open the camera in the V380 app for a few seconds to wake it. The V380 app viewing the camera can also keep it busy.
- **A V380 shows "This browser can't play H.265".** Use a browser with HEVC playback (Safari, or Chrome/Edge on hardware with H.265 decoding).
- **Nothing loads from other devices.** Check the firewall allows port 8090, and that you are using the server's address, not `localhost`.
- **The log:** `docker compose logs -f`, `journalctl -u cctv-viewer -f`, or `cctv-viewer.log` in the run directory. Camera passwords in it are masked.
