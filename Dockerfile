# Use a smaller base image for the build stage
FROM golang:1.27.5-alpine AS builder

LABEL stage=gobuilder

ARG TARGETARCH
ARG VERSION
ENV CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH}

# Combine apk commands into one to reduce layer size
RUN apk update --no-cache && apk add --no-cache tzdata ca-certificates

WORKDIR /build

# Copy go.mod and go.sum first to take advantage of Docker caching
COPY go.mod go.sum ./
RUN go mod download

# Copy the rest of the application code
COPY . .

# Build the binary with version and build time
RUN BUILD_TIME=$(date -u +"%Y-%m-%d %H:%M:%S") && \
    go build -ldflags="-s -w -X 'github.com/perfect-panel/server/pkg/constant.Version=${VERSION}' -X 'github.com/perfect-panel/server/pkg/constant.BuildTime=${BUILD_TIME}'" -o /app/ppanel-server ppanel.go

FROM debian:trixie-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata curl \
    && rm -rf /var/lib/apt/lists/*

ENV TZ=Asia/Shanghai

COPY --from=builder /app/ppanel-server /app/ppanel-server
COPY --from=builder /build/config.yaml.example /opt/ppanel/config.yaml.example

RUN useradd -r -s /usr/sbin/nologin -d /opt/ppanel ppanel

RUN mkdir -p /opt/ppanel && chown -R ppanel:ppanel /opt/ppanel
WORKDIR /opt/ppanel

USER ppanel

HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
    CMD ["/app/ppanel-server", "healthcheck", "--config", "/opt/ppanel/config.yaml"]

EXPOSE 8080

CMD ["/app/ppanel-server", "run", "--config", "/opt/ppanel/config.yaml"]
