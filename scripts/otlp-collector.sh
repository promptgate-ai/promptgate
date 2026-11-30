#!/bin/sh
# Copyright © 2026 Akyros Labs LLC. All rights reserved.
# SPDX-License-Identifier: BUSL-1.1
#
# Checks PromptGate's OTLP encoding against a real OpenTelemetry
# Collector: starts the collector in Docker with a file exporter, runs
# internal/otlp's TestCollector* (traces, metrics and logs; protobuf and
# JSON), stops it again.
#
#   scripts/otlp-collector.sh            # collector image as pinned below
#   OTELCOL_IMAGE=… scripts/otlp-collector.sh
set -eu

IMAGE="${OTELCOL_IMAGE:-otel/opentelemetry-collector-contrib:0.139.0}"
PORT="${OTLP_PORT:-14318}"
NAME="promptgate-otlp-check-$$"
dir=$(mktemp -d)
trap 'docker rm -f "$NAME" >/dev/null 2>&1 || true; rm -rf "$dir"' EXIT INT TERM

mkdir -p "$dir/out"
chmod 777 "$dir/out"
cat > "$dir/config.yaml" <<YAML
receivers:
  otlp:
    protocols:
      http:
        endpoint: 0.0.0.0:4318
exporters:
  file:
    path: /out/telemetry.json
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [file]
    metrics:
      receivers: [otlp]
      exporters: [file]
    logs:
      receivers: [otlp]
      exporters: [file]
YAML

docker run -d --name "$NAME" -p "127.0.0.1:$PORT:4318" \
  -v "$dir/config.yaml:/etc/otelcol-contrib/config.yaml:ro" -v "$dir/out:/out" "$IMAGE" >/dev/null

i=0
until curl -s -o /dev/null "http://127.0.0.1:$PORT/v1/traces" -X POST -H 'Content-Type: application/json' -d '{}'; do
  i=$((i + 1))
  if [ "$i" -gt 60 ]; then
    docker logs "$NAME" >&2
    echo "otlp-collector: the collector didn't start" >&2
    exit 1
  fi
  sleep 0.5
done

PROMPTGATE_OTLP_COLLECTOR="http://127.0.0.1:$PORT" PROMPTGATE_OTLP_OUT="$dir/out/telemetry.json" \
  go test -count=1 -run "TestCollector" -v ./internal/otlp
