FROM node:24-alpine AS frontend
WORKDIR /app
COPY package*.json ./
RUN --mount=type=secret,id=ca,target=/run/secrets/ca if [ -f /run/secrets/ca ]; then export NODE_EXTRA_CA_CERTS=/run/secrets/ca; fi; npm ci --ignore-scripts --no-audit --no-fund
COPY frontend frontend
COPY examples examples
RUN npm run build
FROM scratch AS source
COPY cmd /cmd
COPY api /api
COPY internal /internal
COPY engine /engine
COPY --from=frontend /app/cmd/orvex/web /cmd/orvex/web
FROM golang:1.24-alpine AS build
WORKDIR /app
COPY go.mod go.sum ./
RUN --mount=type=secret,id=ca,target=/run/secrets/ca if [ -f /run/secrets/ca ]; then export SSL_CERT_FILE=/run/secrets/ca; fi; go mod download
COPY --from=source / /app/
RUN CGO_ENABLED=0 go build -o /orvex ./cmd/orvex
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /orvex /orvex
USER 65532:65532
ENTRYPOINT ["/orvex","engine"]
