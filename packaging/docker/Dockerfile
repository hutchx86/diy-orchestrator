FROM golang:1.26 AS build
ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/diyorchestrator ./cmd/diyorchestrator
RUN scripts/build-integrations.sh /out/integrations "$TARGETOS" "$TARGETARCH"

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/diyorchestrator /usr/local/bin/diyorchestrator
COPY --from=build /out/integrations /etc/diy-orchestrator/integrations
EXPOSE 8095
ENTRYPOINT ["/usr/local/bin/diyorchestrator"]
