# Limitations

- diy-port, diy-key and diy-sdwan implement the reporter and control client.
  diy-switch and diy-phone do not.
- The latest report is kept per project. Numeric sparkline samples stay in
  SQLite for seven days, and the newest 120 per project are loaded after a
  restart. Entity and state history is not stored.
- Host-managed provisioning supports diy-port, diy-key and diy-sdwan, on
  Linux/systemd. macOS supports monitoring and self-update only.
- Commands and their history are in memory only. A restart drops the queue.
- No command approval workflow exists. A user with edit access can queue any
  action the agent advertises; destructive actions need a confirmation.
- No write path exists beyond the catalogued control actions.
- Keys renew in place while active. They do not rotate automatically; use the
  rotate action when a new secret is wanted.
- Drop-in integrations can add manifests and plugin binaries without changing
  the server, but their capabilities are limited to the supported provider
  contract.
