# Troubleshooting

Start with:

```bash
mitosis doctor
mitosis status
mitosis sync status
```

## Docker is missing or not running

Symptoms:

- `mitosis doctor` reports Docker failure
- `mitosis setup` fails during prerequisite checks
- `mitosis daemon` cannot start branch containers

Fix:

```bash
docker info
sudo systemctl status docker
sudo systemctl start docker
```

Install Docker if needed, then rerun `mitosis doctor`.

## ZFS is missing or the pool is wrong

Symptoms:

- `mitosis doctor` reports ZFS failure
- `mitosis setup` cannot detect a pool
- branch creation fails while cloning datasets

Fix:

```bash
zfs version
zpool list
zfs list
```

Verify that the configured `host.zfs_pool` exists and that the mitosis process can access it.

## `mydumper` or `myloader` is not installed

Symptoms:

- `mitosis admin health` reports missing `mydumper` or `myloader`
- `mitosis admin sync init --confirm` fails before dump or load begins

Fix:

```bash
which mydumper
which myloader
```

Install the `mydumper` package that includes both binaries, then rerun:

```bash
mitosis admin sync plan
mitosis admin sync init --confirm --force
```

## Server config is invalid

Symptoms:

- `mitosis admin health --config /var/lib/mitosis/server.yaml` fails
- `mitosis admin daemon` exits on startup

Fix:

- Re-run `mitosis admin host init --force` if the template was only partially generated
- Validate YAML indentation and secret references
- Confirm the environment variables in `mitosis.env` exist

Useful command:

```bash
mitosis admin health --config /var/lib/mitosis/server.yaml
```

## Initial sync failed

Symptoms:

- `mitosis admin sync status` shows phase `error`
- `mitosis admin sync init --confirm` exits with recovery guidance

Fix:

- If the error is replication-related:

```bash
mitosis admin sync repair
```

- Otherwise, restart the sync from scratch:

```bash
mitosis admin sync plan
mitosis admin sync init --confirm --force
```

Also verify:

- Source DB hostname, port, and credentials
- Network path from the EC2 host to the source database
- Free disk space in the ZFS pool

## TLS or authentication failures

Symptoms:

- `mitosis status` fails with unauthorized or TLS verification errors

Fix:

- Confirm the API token in client config matches the server token
- Confirm the CA cert path points to the generated `ca.pem`
- For local development only, use:

```bash
mitosis status --insecure-skip-tls-verify
```

## Branch creation fails

Symptoms:

- `mitosis branch create ...` is rejected

Common causes:

- No successful sync yet
- Required branch prefix is missing
- Max branch count reached
- Requested snapshot does not exist

Fixes:

```bash
mitosis status
mitosis branch list
mitosis sync status
```

Then either:

- Create the branch with the required prefix
- Delete an old branch
- Re-run sync if no base snapshot exists

## Cannot connect to a branch

Symptoms:

- `mitosis branch connect <name>` fails
- MySQL cannot reach the branch port

Fix:

- Confirm the branch is running:

```bash
mitosis branch list
```

- Resume it if needed:

```bash
mitosis branch resume <name>
```

- Check security group rules for the branch port range
- If your team uses a bastion, use `--tunnel`

## Branch disk usage looks wrong

Symptoms:

- `mitosis branch list` shows unexpected disk deltas
- `mitosis status` shows unexpected branch disk totals

Fix:

- Verify the branch dataset exists:

```bash
zfs list | grep mitosis
```

- Confirm the branch was cloned from the expected snapshot
- Check whether old branches are still present and consuming space

## When in doubt

Use the CLI’s contextual recovery hints first. If the problem persists:

```bash
mitosis status --json
mitosis sync status --json
mitosis branch list --json
```

Those outputs are the fastest way to capture the current state for debugging.
