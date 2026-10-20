# PromptGate — container image (built by GoReleaser from the release binary)
# Copyright © 2026 Akyros Labs LLC. All rights reserved.
# SPDX-License-Identifier: BUSL-1.1
#
#   docker run -p 7878:7878 -p 7879:7879 -e OPENAI_API_KEY ghcr.io/promptgate-ai/promptgate
#
# The web UI listens on 7879; the first start prints the admin password
# (docker logs) and saves it in /data/ui-initial-password.
#
# Config (optional): mount promptgate.yaml at /config/promptgate/promptgate.yaml
# Data (request log): mount a volume at /data

FROM busybox:1.37 AS dirs
RUN mkdir -p /config/promptgate /data

# Distroless: CA certificates and tzdata, no shell, runs as uid 65532.
FROM gcr.io/distroless/static-debian12:nonroot
ARG TARGETPLATFORM
COPY --from=dirs --chown=65532:65532 /config /config
COPY --from=dirs --chown=65532:65532 /data /data
COPY $TARGETPLATFORM/promptgate /usr/bin/promptgate

ENV XDG_CONFIG_HOME=/config \
    PROMPTGATE_DATA_DIR=/data \
    PROMPTGATE_LISTEN=0.0.0.0:7878 \
    PROMPTGATE_UI_LISTEN=0.0.0.0:7879

EXPOSE 7878 7879
VOLUME ["/data"]
USER 65532:65532
ENTRYPOINT ["/usr/bin/promptgate"]
CMD ["start"]
