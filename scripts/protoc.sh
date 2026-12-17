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

# Python stubs for sdk/python/orvex_worker. Needs python3 -m pip install grpcio-tools.
out=$(mktemp -d)
python3 -m grpc_tools.protoc -I proto --python_out="$out" --grpc_python_out="$out" orvex/worker/v1/worker.proto
cp "$out"/orvex/worker/v1/worker_pb2.py "$out"/orvex/worker/v1/worker_pb2_grpc.py sdk/python/orvex_worker/_pb/
sed -i.bak 's/^from orvex.worker.v1 import worker_pb2 as/from . import worker_pb2 as/' sdk/python/orvex_worker/_pb/worker_pb2_grpc.py
rm -rf "$out" sdk/python/orvex_worker/_pb/worker_pb2_grpc.py.bak
