FROM golang:1.24 AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/diyorchestrator ./cmd/diyorchestrator

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/diyorchestrator /usr/local/bin/diyorchestrator
EXPOSE 8095
ENTRYPOINT ["/usr/local/bin/diyorchestrator"]
CMD ["-config", "/etc/diy-orchestrator/targets.json", "-listen", "0.0.0.0:8095"]
