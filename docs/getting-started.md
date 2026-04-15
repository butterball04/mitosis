# Getting Started

This guide walks an operator from a fresh host to a usable development branch.

## 1. Install the CLI

Via the public Homebrew tap (recommended — works for colleagues without repo access):

```bash
brew tap butterball04/tap
brew install mitosis
mitosis version
```

From source (requires repo access):

```bash
go install ./cmd/mitosis
mitosis version
```

For airgapped or CI environments that cannot use Homebrew, the legacy
`scripts/install.sh` still works with a `GITHUB_TOKEN` that has `repo`
scope on the private source repo.

## 2. Provision the branch host

Review and copy the example Terraform variables, then apply:

```bash
cp infra/terraform.tfvars.example infra/terraform.tfvars
cd infra
terraform init
terraform apply
```

After apply finishes, use the printed SSH command to log into the EC2 host.

## 3. Run guided server setup

On the EC2 host:

```bash
mitosis setup
```

The guided flow will:

- Validate Docker, ZFS, and `mydumper`
- Prompt for source database connectivity
- Create `mitosis_dump` and `mitosis_repl`
- Generate TLS certs, API token, and `mitosis.env`
- Write `server.yaml`
- Generate the systemd unit

For automation, the same flow can run non-interactively:

```bash
mitosis setup --non-interactive \
  --source-host <source-db-host> \
  --source-port 3306 \
  --admin-user <admin-user> \
  --admin-password <admin-password> \
  --advertise-address <branch-hostname> \
  --zfs-pool <zfs-pool>
```

## 4. Start the daemon

If setup successfully wrote the systemd unit:

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now mitosis
sudo journalctl -u mitosis -f
```

If you are running it manually:

```bash
mitosis daemon --config /var/lib/mitosis/server.yaml
```

## 5. Run the initial sync

Kick off the first sync and watch progress:

```bash
mitosis sync init
```

Or background it and poll later:

```bash
mitosis sync init --background
mitosis sync status
```

Wait until the sync phase is `ready`.

## 6. Configure a client machine

On a developer machine:

```bash
mitosis init
```

Update the generated client config with:

- API URL from the `mitosis setup` summary
- API token from the same summary
- CA certificate path if you are using the generated TLS certs

Sanity-check connectivity:

```bash
mitosis status
mitosis doctor
```

## 7. Create the first branch

```bash
mitosis branch create dev-demo
mitosis branch list
```

If your server requires a prefix, use that prefix here:

```bash
mitosis branch create dev-demo --ttl 24h
```

## 8. Connect to the branch

Show credentials:

```bash
mitosis branch connect dev-demo
```

Open a local MySQL shell:

```bash
mitosis branch connect dev-demo --shell
```

If your team uses an SSH bastion:

```bash
mitosis branch connect dev-demo --tunnel
```

## 9. Clean up

Delete the branch when you are done:

```bash
mitosis branch delete dev-demo
```

If you want to stop compute but keep the dataset:

```bash
mitosis branch suspend dev-demo
mitosis branch resume dev-demo
```

## 10. Useful follow-up commands

```bash
mitosis status --json
mitosis branch list --json
mitosis sync snapshots
```

If anything fails, start with [docs/troubleshooting.md](troubleshooting.md).
