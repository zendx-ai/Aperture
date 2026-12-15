FROM ubuntu:24.04@sha256:a853f94d226358a79c740cfc7bce0c289748f3fe3488d921d038ccd752c61b60
ARG DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates curl xz-utils xvfb socat libnss3 libatk-bridge2.0-0 \
    libx11-xcb1 libxcomposite1 libxdamage1 libxfixes3 libxrandr2 libgbm1 \
    libasound2t64 libpango-1.0-0 libcairo2 libatspi2.0-0 libxkbcommon0 \
    libdrm2 libgtk-3-0t64 libdbus-1-3 fonts-noto-cjk \
    && rm -rf /var/lib/apt/lists/*
ARG ENGINE_VERSION=150.0.7871.186
ARG ENGINE_SHA256=48eff860053efd9ad498d51370f0a1f59f983df39c02a72ad2a8682cdead4055
RUN mkdir -p /opt/chromium && \
    curl --fail --location --retry 3 --output /tmp/chromium.tar.xz \
      "https://github.com/adryfish/fingerprint-chromium/releases/download/${ENGINE_VERSION}/ungoogled-chromium-${ENGINE_VERSION}-1-x86_64_linux.tar.xz" && \
    printf '%s  /tmp/chromium.tar.xz\n' "$ENGINE_SHA256" | sha256sum --check && \
    tar -xf /tmp/chromium.tar.xz -C /opt/chromium --strip-components=1 && \
    rm /tmp/chromium.tar.xz && /opt/chromium/chrome --version && \
    useradd --uid 10001 --create-home aperture
RUN apt-get update && apt-get install -y --no-install-recommends xdotool \
    && rm -rf /var/lib/apt/lists/*
COPY entrypoint.sh /usr/local/bin/aperture-browser
COPY aperture-worker-relay /usr/local/bin/aperture-worker-relay
COPY ENGINE-NOTICE.md FINGERPRINT-LICENSE.txt /opt/aperture/
RUN chmod 755 /usr/local/bin/aperture-browser /usr/local/bin/aperture-worker-relay
LABEL io.aperture.engine="fingerprint" \
      io.aperture.engine.version="150.0.7871.186" \
      io.aperture.engine.sha256="48eff860053efd9ad498d51370f0a1f59f983df39c02a72ad2a8682cdead4055" \
      io.aperture.input.origin="x11-corner-v2-relay2" \
      io.aperture.engine.preset="linux-software-canvas-off-v1"
USER aperture
ENV DISPLAY=:99 HOME=/tmp/aperture-home
EXPOSE 9222
ENTRYPOINT ["/usr/local/bin/aperture-browser"]
