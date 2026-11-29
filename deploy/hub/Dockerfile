# Build with the repository root as the Docker context.
FROM --platform=$BUILDPLATFORM golang:1.26.11-alpine AS builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
COPY internal/ internal/
COPY cmd/ssh-launchpad-hub/ cmd/ssh-launchpad-hub/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/ssh-launchpad-hub ./cmd/ssh-launchpad-hub && \
    mkdir /out/data && chown 65532:65532 /out/data && chmod 0700 /out/data

FROM scratch
COPY --from=builder /out/ssh-launchpad-hub /ssh-launchpad-hub
COPY --from=builder --chown=65532:65532 /out/data /data
USER 65532:65532
EXPOSE 18765 18766
VOLUME ["/data"]
ENTRYPOINT ["/ssh-launchpad-hub"]
CMD ["--allow-container-bind", "--private-listen", "0.0.0.0:18765", "--public-listen", "0.0.0.0:18766", "--data", "/data"]
