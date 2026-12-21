FROM --platform=$BUILDPLATFORM node:24-alpine AS frontend
WORKDIR /app
COPY package*.json ./
RUN --mount=type=secret,id=ca,target=/run/secrets/ca if [ -f /run/secrets/ca ]; then export NODE_EXTRA_CA_CERTS=/run/secrets/ca; fi; npm ci --ignore-scripts --no-audit --no-fund
COPY frontend frontend
COPY examples examples
COPY sdk/react sdk/react
RUN npm run build
FROM scratch AS source
COPY cmd /cmd
COPY api /api
COPY internal /internal
COPY engine /engine
COPY worker /worker
COPY plugin/examples /plugin/examples
COPY --from=frontend /app/cmd/orvex/web /cmd/orvex/web
# Cross-compile on the build machine: no emulation for other platforms.
FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /app
COPY go.mod go.sum ./
RUN --mount=type=secret,id=ca,target=/run/secrets/ca if [ -f /run/secrets/ca ]; then export SSL_CERT_FILE=/run/secrets/ca; fi; go mod download
COPY --from=source / /app/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -buildvcs=false -ldflags="-s -w -X main.buildVersion=$VERSION" -o /orvex ./cmd/orvex
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /orvex /orvex
USER 65532:65532
ENTRYPOINT ["/orvex","engine"]
