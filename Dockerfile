# syntax=docker/dockerfile:1
# CCTV Viewer: the gateway (with the web page built in), go2rtc and the
# patched V380Decoder in one small image. Every compile step runs on the
# build machine and cross-compiles, so an ARM image builds quickly anywhere:
#   docker build -t cctv-viewer .
#   docker buildx build --platform linux/arm/v7 -t cctv-viewer:armv7 --load .
# Built without V380 support (smaller, no .NET step): --build-arg V380=0

ARG GO2RTC_IMAGE=alexxit/go2rtc:1.11.0
ARG V380=1

# --- web page ---------------------------------------------------------------
FROM --platform=$BUILDPLATFORM node:26-bookworm-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# --- gateway ----------------------------------------------------------------
FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm AS gateway
ARG TARGETOS TARGETARCH TARGETVARIANT
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY web/embed.go ./web/embed.go
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOARM=${TARGETVARIANT#v} \
    go build -trimpath -ldflags="-s -w" -o /out/cctv-viewer ./cmd/cctv-viewer

# --- V380Decoder: upstream at a pinned commit plus patches/v380 ---------------
FROM --platform=$BUILDPLATFORM mcr.microsoft.com/dotnet/sdk:10.0.405 AS v380-1
ARG TARGETARCH
ENV DOTNET_CLI_TELEMETRY_OPTOUT=1 DOTNET_NOLOGO=1
COPY patches/v380 /patches
RUN git clone -q https://github.com/PyanSofyan/V380Decoder /src \
 && git -C /src checkout -q "$(tr -d ' \n' < /patches/UPSTREAM_COMMIT)" \
 && for p in /patches/*.patch; do git -C /src apply "$p"; done
RUN case "$TARGETARCH" in \
      amd64) rid=linux-x64 ;; arm64) rid=linux-arm64 ;; arm) rid=linux-arm ;; \
      *) echo "no V380Decoder build for $TARGETARCH" >&2; exit 1 ;; \
    esac \
 && dotnet publish /src/V380Decoder.csproj -c Release -r "$rid" --self-contained -o /out/v380 -nologo

FROM --platform=$BUILDPLATFORM busybox AS v380-0
RUN mkdir -p /out/v380

FROM v380-${V380} AS v380

# --- the /config folder: owned by the image's user, mode 700 -----------------
FROM --platform=$BUILDPLATFORM busybox AS dirs
RUN mkdir -p /seed && mkdir -m 700 /seed/config

FROM ${GO2RTC_IMAGE} AS go2rtc

# --- the image ----------------------------------------------------------------
# glibc and libstdc++ for the .NET decoder; no shell; runs as uid 65532.
FROM gcr.io/distroless/cc-debian12:nonroot
COPY --from=go2rtc /usr/local/bin/go2rtc /app/go2rtc
COPY --from=v380 /out/v380 /app/v380
COPY --from=gateway /out/cctv-viewer /app/cctv-viewer
COPY LICENSE THIRD-PARTY-NOTICES.md /app/
COPY licenses /app/licenses
COPY --from=dirs --chown=65532:65532 /seed/ /
# the decoder needs no ICU (no culture-specific text)
ENV DOTNET_SYSTEM_GLOBALIZATION_INVARIANT=1
VOLUME /config
EXPOSE 8090
ENTRYPOINT ["/app/cctv-viewer", "serve", \
  "-config", "/config/cameras.conf", \
  "-secrets", "/config/secrets.env", \
  "-go2rtc", "/app/go2rtc", \
  "-decoder", "/app/v380/V380Decoder", \
  "-run-dir", "/tmp/cctv-viewer", \
  "-log-file", "-"]
# Extra flags (see docs/install.md), e.g. which networks may change settings.
CMD ["-settings-from", "192.168.0.0/24"]
