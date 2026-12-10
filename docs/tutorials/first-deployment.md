# First deployment

This creates one project and proves that its first report is accepted. You need
a reachable orchestrator, the local administrator account, and either a target
device or mock mode.

## Start a test instance

```sh
go build -o diyorchestrator ./cmd/diyorchestrator
./scripts/build-integrations.sh ../build/dev-integrations
cat > .env <<'EOF'
DIY_ORCH_LISTEN=127.0.0.1:8095
DIY_ORCH_PUBLIC_URL=http://127.0.0.1:8095
DIY_ORCH_PROTOCOL=http
DIY_ORCH_INTEGRATION_DIR=../build/dev-integrations
DIY_ORCH_MOCK=1
EOF
chmod 0600 .env
./diyorchestrator
```

Open `http://127.0.0.1:8095/`. The first visit asks for the one-time setup code
printed in the log. Mock mode seeds four synthetic deployments in a temporary
state directory.

## Create the project

Open **Deployments**, choose **New deployment**, then pick the device kind.
Choose one method:

- **Quick install** creates the project, issues a one-time enrollment token and
  returns one command. The command installs the daemon and redeems the token
  for its report and control keys. Available where the integration supplies a
  bootstrap.
- **Manual install** creates the project and issues the report and control keys,
  but does not install anything.
- **Import existing** is for an already running daemon. Put the report endpoint
  and keys into its environment and restart it.

The report and control keys are shown once.

## Send the first report

A project reports to the endpoint shown on its page:

```sh
curl -s -o /dev/null -w '%{http_code}\n' \
  -H "Authorization: Bearer diyo_..." \
  -H "Content-Type: application/json" \
  --data @report.json \
  http://127.0.0.1:8095/api/v1/report
```

A `202` means the report was accepted. The deployment card should show the new
report and the current health. A `401` means the key is wrong, expired or
revoked. A `409` means the report kind does not match the project kind.

The full payload and response contract is in
[the API reference](../reference/api.md).
