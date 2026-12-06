# Drop-in integrations

The orchestrator can load an integration from a manifest without any Go code
change. The manifest describes the deployment type, actions, installer and
generic tables. The integration's agent still speaks the normal `diy.info/v1`
report and control protocol.

## Directory layout

Point the orchestrator at a directory with one subdirectory per integration:

    <integration-dir>/
      diy-demo/
        integration.json
        install.sh

Enable it with:

    diyorchestrator -integration-dir /path/to/integrations

or through the supervisor:

    DIY_ORCH_INTEGRATION_DIR=/path/to/integrations scripts/live-supervisor.sh

The loader walks the directory for `integration.json`. A missing directory is
not an error. An invalid manifest is logged and skipped; the rest still load.
Two manifests with the same `kind` or `path` are rejected.

## Manifest

The current contract is `diy.orchestrator.integration/v1`.

    {
      "schema": "diy.orchestrator.integration/v1",
      "id": "diy-demo",
      "kind": "diy-demo",
      "path": "diy-demo",
      "name": "diy-demo",
      "mark": "DM",
      "class": "k-other",
      "summary": "Example manifest-only integration.",
      "requirements": "Nothing.",
      "order": 100,
      "group_order": 100,
      "nav_nodes": ["deployments"],
      "primary_metric": "demo.value",
      "install": {
        "script": "install.sh",
        "script_name": "diy-demo.sh",
        "console": "ignored"
      },
      "actions": [],
      "entity": {"kind": "widget", "label": "Widgets"},
      "panels": []
    }

### Fields

| Field | Meaning |
| --- | --- |
| `schema` | Must be `diy.orchestrator.integration/v1`. |
| `kind` | Report kind. Required, `[a-z][a-z0-9-]*`. |
| `path` | Setup URL segment. Defaults to `kind`. |
| `id` | Stable identifier. Defaults to `kind`. |
| `name`, `mark`, `class` | Deployment card and badge. `class` defaults to `k-other`. |
| `summary`, `requirements`, `guide_url` | Setup text. |
| `order`, `group_order` | Catalog and deployment-group order. |
| `hidden` | Keep it out of the deployment catalog (for UI-only modules). |
| `nav_nodes` | Core nav keys this integration contributes, currently `deployments` and `hosts`. |
| `primary_metric` | Metric key used by the fleet sparkline. |
| `quick` | Offer the quick-install flow. |

### Install

`script` is resolved relative to the manifest and must stay inside the
integration directory. `script_name` is the `/install/<name>` route; it
defaults to `<id>.sh`. `console` is `ignored`, `optional` or `required`.
`parent` and `accel` say whether the installer accepts those options.

For host deployment, add:

    "install": {
      "script": "install.sh",
      "script_name": "diy-demo.sh",
      "host_installer": "/install/diy-demo.sh",
      "unit_pattern": "diy-demo-%s.service",
      "source_dir": "/opt/diy-demo",
      "interface": "",
      "single_instance": false,
      "result": {}
    }

`host_installer` must start with `/install/`. `unit_pattern` uses one `%s` for
the instance name, or no `%s` for a fixed unit. `result` is merged into the
`host.deploy` result.

### Actions

Actions use the same shape as the built-in catalog:

    {
      "name": "demo.ping",
      "group": "Demo",
      "label": "Ping",
      "description": "Ask the demo agent to return a value.",
      "destructive": false,
      "interruptive": false,
      "long_running": false,
      "secret_results": [],
      "fields": [
        {"name": "message", "label": "Message", "type": "text", "required": true}
      ]
    }

Field types are `text`, `number`, `bool`, `select`, `list` and `secret`.
`options_from` uses an entity kind, for example `site`.

The agent still executes the action. The orchestrator only queues it and
checks that the report advertised the action in `capabilities`.

### Generic panels

A manifest can render tables from reported entities without a template:

    "entity": {"kind": "widget", "label": "Widgets"},
    "panels": [
      {
        "title": "Widgets",
        "sub": "From the last report",
        "entity_kind": "widget",
        "columns": [
          {"label": "Name", "source": "name"},
          {"label": "Health", "source": "health"},
          {"label": "Status", "source": "state:status"},
          {"label": "Value", "source": "metric:value"}
        ]
      }
    ]

Column sources are `id`, `name`, `health`, `state:<key>` and `metric:<key>`.
Metrics use the same unit formatting as the core pages.

## Loading boundary

A manifest is registered when it loads. It is loaded unless disabled with
`-disable-integrations <kind>` or `DIY_ORCH_DISABLE_INTEGRATIONS=<kind>`.
Unknown kinds receive `422 unknown_integration`; installed but unloaded kinds
receive `503 integration_not_loaded` with `Retry-After`. See `docs/api.md`.

## Limits

- The manifest path covers metadata, actions, installers and generic entity
  tables. Custom editors or non-generic visualisations still need a compiled
  integration until the out-of-process view contract exists.
- The core stores generic projects, keys, reports, samples and commands. A
  manifest integration does not get its own table. If it needs one, it should
  own that schema in its own service.
- Manifests are trusted local configuration. Signing and capability scoping are
  a later step.
