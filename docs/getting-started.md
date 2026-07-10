# Getting Started

This guide walks an operator from a fresh host to a usable development branch.

## 1. Install the CLI

Via the public Homebrew tap:

```bash
brew tap butterball04/tap
brew install mitosis
mitosis version
```

From source:

```bash
git clone https://github.com/butterball04/mitosis.git
cd mitosis
go build -o ./bin/mitosis ./cmd/mitosis
mitosis version
```

Or use the checksum-verified public release installer:

```bash
curl -fsSL https://raw.githubusercontent.com/butterball04/mitosis/main/scripts/install.sh | sh
```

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
mitosis admin connector add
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
mitosis admin connector add --non-interactive \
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
mitosis admin daemon --config /var/lib/mitosis/server.yaml
```

## 5. Run the initial sync

Kick off the first sync and watch progress:

```bash
mitosis admin sync init
```

Or background it and poll later:

```bash
mitosis admin sync init --background
mitosis admin sync status
```

Wait until the sync phase is `ready`.

## 6. Configure a client machine

On a developer machine:

```bash
mkdir -p ~/.mitosis
$EDITOR ~/.mitosis/config.yaml
```

For a direct or VPN connection:

```yaml
api:
  url: "https://mitosis.internal:8400"
  token:
    file: "/home/alice/.mitosis/token"
  ca_cert_file: "/home/alice/.mitosis/ca.pem"
```

For a private EC2 host reached through SSM, first forward the API port using
the Terraform output `ssm_api_tunnel_command`, then configure branch tunnels:

```yaml
api:
  url: "https://127.0.0.1:18400"
  token:
    file: "/home/alice/.mitosis/token"
  ca_cert_file: "/home/alice/.mitosis/ca.pem"
connect:
  tunnel:
    enabled: true
    transport: "ssm"
    instance_id: "i-0123456789abcdef0"
    aws_region: "us-east-1"
    aws_profile: "engineering"
    remote_host: "127.0.0.1"
    local_host: "127.0.0.1"
```

The client configuration needs:

- API URL from the `mitosis setup` summary
- API token from the same summary
- CA certificate path if you are using the generated TLS certs

Sanity-check connectivity:

```bash
mitosis status
mitosis admin health
```

## 7. Create the first branch

```bash
mitosis create dev-demo
mitosis list
```

If your server requires a prefix, use that prefix here:

```bash
mitosis create dev-demo --ttl 24h
```

## 8. Connect to the branch

Show credentials:

```bash
mitosis connect dev-demo
```

Open a local MySQL shell:

```bash
mitosis connect dev-demo --shell
```

If your team uses an SSH bastion:

```bash
mitosis connect dev-demo --tunnel --shell

Run a coding agent or test command with an injected branch URL:

```bash
mitosis exec dev-demo --env DATABASE_URL -- npm test
```

## 9. Clean up

Delete the branch when you are done:

```bash
mitosis delete dev-demo
```

If you want to stop compute but keep the dataset:

```bash
mitosis admin suspend dev-demo
```

## 10. Useful follow-up commands

```bash
mitosis status --json
mitosis list --json
mitosis admin sync snapshots
```

If anything fails, start with [docs/troubleshooting.md](troubleshooting.md).
