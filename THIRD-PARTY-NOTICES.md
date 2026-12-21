# Third-party software

CCTV Viewer is MIT-licensed (see [LICENSE](LICENSE)). What you build or install from this
repository also includes the software below, each under its own license. The full license
texts are in [`licenses/`](licenses/).

## In the gateway (`cctv-viewer`)

The Go program, with the web page built into it.

| Package | Version | License | License text |
|---|---|---|---|
| [github.com/coder/websocket](https://github.com/coder/websocket) | 1.8.17 | ISC | `licenses/coder-websocket.txt` |
| [golang.org/x/crypto](https://pkg.go.dev/golang.org/x/crypto) | 0.62.0 | BSD-3-Clause | `licenses/golang-x-crypto.txt` |
| [gopkg.in/yaml.v3](https://github.com/go-yaml/yaml) | 3.0.1 | MIT and Apache-2.0 | `licenses/yaml-v3.txt`, `licenses/apache-2.0.txt` |
| [Preact](https://preactjs.com) | 11.3.0 | MIT | `licenses/preact.txt` |
| go2rtc's player, `web/src/vendor/video-rtc.js` | from go2rtc 1.11.0 | MIT | `licenses/go2rtc.txt` |
| The Go standard library and runtime | Go 1.27 | BSD-3-Clause | <https://go.dev/LICENSE> |

## go2rtc

The video relay, downloaded by `scripts/fetch-go2rtc.sh` (or copied from the official image in
the Docker build) and installed next to the gateway, unchanged.

| Package | Version | License | License text |
|---|---|---|---|
| [go2rtc](https://github.com/AlexxIT/go2rtc) | 1.11.0 | MIT | `licenses/go2rtc.txt`; its own dependencies are listed in its repository |

## The V380 decoder (only with V380 support)

Built by `scripts/build-v380.sh` from [V380Decoder](https://github.com/PyanSofyan/V380Decoder),
with the changes in `patches/v380/`. **V380Decoder's upstream publishes no license**, so it is
not included in this repository: the build downloads it. Build and use it on that basis.

The decoder is published self-contained, so it also contains:

| Package | Version | License | License text |
|---|---|---|---|
| [.NET runtime](https://github.com/dotnet/runtime) | 10.0 | MIT | `licenses/dotnet-runtime.txt`, and the runtime's own third-party notices in `licenses/dotnet-runtime-third-party-notices.txt` |
| [SixLabors.ImageSharp](https://github.com/SixLabors/ImageSharp) | 3.1.12 | Six Labors Split License 1.0 | `licenses/sixlabors-imagesharp.txt`. CCTV Viewer is open source, so its Apache-2.0 terms apply: `licenses/apache-2.0.txt` |
| [H264Sharp](https://github.com/ReferenceType/H264Sharp) | 1.6.0 | MIT | `licenses/h264sharp.txt` |
| [OpenH264](https://github.com/cisco/openh264) (Linux builds only, `libopenh264-2.4.1-*.so`) | 2.4.1 | BSD-2-Clause | `licenses/openh264.txt` |

H.264 is covered by patents. Cisco pays the royalties for OpenH264 binaries that are downloaded
from Cisco directly; a copy bundled inside another package, as here, is not covered by that
arrangement. See <https://www.openh264.org/faq.html>.

## The Docker image

The image is based on [`gcr.io/distroless/cc-debian12`](https://github.com/GoogleContainerTools/distroless),
which holds a few Debian packages (the C library, the C++ runtime, OpenSSL, CA certificates,
time zones and the like), each under its own license. Their copyright files are inside the
image, in `/usr/share/doc/*/copyright`.
