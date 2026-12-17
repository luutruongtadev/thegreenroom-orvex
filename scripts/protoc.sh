#!/bin/sh
# Regenerates api/workerpb from proto/. Needs protoc (or python3 -m
# grpc_tools.protoc) and, on PATH:
#   go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.9
#   go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1
set -eu
cd "$(dirname "$0")/.."
if command -v protoc >/dev/null; then protoc=protoc; else protoc="python3 -m grpc_tools.protoc"; fi
$protoc -I proto \
  --go_out=. --go_opt=module=github.com/luutruongtadev/thegreenroom-orvex \
  --go-grpc_out=. --go-grpc_opt=module=github.com/luutruongtadev/thegreenroom-orvex \
  orvex/worker/v1/worker.proto
