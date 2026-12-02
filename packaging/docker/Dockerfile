FROM golang:1.26 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/diyorchestrator ./cmd/diyorchestrator

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/diyorchestrator /usr/local/bin/diyorchestrator
EXPOSE 8095
ENTRYPOINT ["/usr/local/bin/diyorchestrator"]
CMD ["-state-dir", "/var/lib/diy-orchestrator", "-listen", "0.0.0.0:8095", "-behind-tls-proxy"]
