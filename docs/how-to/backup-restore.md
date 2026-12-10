# Backup and restore

Stop the service before taking or restoring a backup so SQLite and the JSON
files are consistent. Archive the whole state directory, not just the database:
the pepper and session key are part of it.

```sh
sudo systemctl stop diyorchestrator
sudo scripts/backup-state.sh /var/lib/diy-orchestrator \
  /var/backups/diy-orchestrator-$(date +%F).tar.gz
sudo systemctl start diyorchestrator
```

To restore, stop the service, move the current state directory aside, extract
the archive into the parent directory, restore ownership and modes, then start
the service. Without the original pepper every issued key is invalid. Keep the
state directory at 0700 and its files at 0600.
