# Client Onboarding: Current State & Improvements

> Historical planning document. The implemented production-safe workflow is
> documented in [getting-started.md](getting-started.md); commands and gaps below
> describe the pre-v0.3 state and must not be used as an operator runbook.

## Current Setup Flow

Today, onboarding a client to mitosis requires two personas: **us (the infra operator)** setting up the server, and **the client's developers** using branches. Here's the full flow with every step and friction point documented.

---

### Phase 1: Infrastructure (done by us, on client's EC2)

We need SSH access to an EC2 instance in the client's AWS account.

#### 1.1 Provision the instance

```bash
# We run Terraform or manually create:
# - EC2 instance (t4g.medium, Ubuntu 22.04 ARM64)
# - EBS volume (20GB gp3) for ZFS
# - Security group (ports 22, 8400, 4001-4010)
```

**Friction:** Manual Terraform or console clicks. No one-liner.

#### 1.2 Install dependencies

```bash
ssh ubuntu@<instance-ip>
# Run our setup script:
curl -sL https://raw.githubusercontent.com/butterball04/mitosis/main/scripts/remote-setup.sh | sudo bash
```

This installs: ZFS, Docker, mydumper/myloader, mysql-client, creates ZFS pool, Docker network, pulls MySQL image.

**Friction:** The script is not published anywhere. We SCP it manually today.

#### 1.3 Install mitosis binary

```bash
# Today: cross-compile locally, then wrestle with SCP/S3 to upload
GOOS=linux GOARCH=arm64 go build -o mitosis-linux-arm64 ./cmd/mitosis/
# ... upload dance ...
sudo cp /tmp/mitosis /usr/local/bin/mitosis
```

**Friction:** No published binary. No `apt install`. No `curl | bash` installer. Every deploy is manual.

#### 1.4 Initialize server config

```bash
sudo mitosis doctor                                    # verify prerequisites
sudo mitosis init --server --data-dir /var/lib/mitosis # generate config + TLS certs
sudo vi /var/lib/mitosis/server.yaml                   # edit source DB, advertise_address
```

**Friction:** Must manually edit YAML. No flags to set source host, advertise address, etc. inline.

#### 1.5 Start the daemon

```bash
export MITOSIS_API_TOKEN=$(openssl rand -base64 32)
sudo -E mitosis daemon --config /var/lib/mitosis/server.yaml
```

**Friction:** No systemd service file. Daemon dies on SSH disconnect unless you use nohup/screen/tmux. No auto-restart.

#### 1.6 Run initial sync

```bash
mitosis sync init   # dumps source DB, loads into base, starts replication
```

**Friction:** Can take 30+ minutes for large databases. No progress bar. Must stay connected.

---

### Phase 2: Developer Setup (done by each developer)

#### 2.1 Install CLI

```bash
# Today: no published package
# Developer must either:
#   a) Get the binary from us (email/Slack? S3 link?)
#   b) Build from source (requires Go)
```

**Friction:** This is the #1 blocker. There is no `npm i`, `brew install`, or download link.

#### 2.2 Configure client

```bash
mitosis init --api-url http://<server-ip>:8400 --ca-cert ca.pem
# Or manually create ~/.mitosis/config.yaml
```

**Friction:** Developer needs to know the server IP and token. Token must be shared securely (Slack? email? 1Password?).

#### 2.3 Use branches

```bash
mitosis branch create my-feature    # create isolated DB
mitosis branch connect my-feature   # get connection string
mitosis branch list                 # see all branches
mitosis branch suspend my-feature   # pause when done
mitosis branch delete my-feature    # cleanup
```

**This part works well.** The commands are clean and the output includes everything needed.

---

## Improvement Plan

### Tier 1: Must-have for client demos (this week)

| # | Improvement | Why | Effort |
|---|------------|-----|--------|
| 1 | **GitHub Releases with prebuilt binaries** | Developers need `curl -sL .../install.sh \| bash` or a download link. Without this, every install is manual. | 2h — GitHub Actions workflow |
| 2 | **`mitosis init --server` accepts flags** | `--source-host`, `--advertise-address`, `--token` so you don't have to edit YAML manually. | 1h — add cobra flags |
| 3 | **systemd service file + install script** | `scripts/install-server.sh` that installs binary + systemd unit + starts daemon. Survives reboots. | 1h |
| 4 | **One-line server setup script** | `curl -sL .../install.sh \| sudo bash -s -- --source-host mydb.rds... --token secret` that does everything: install deps, install mitosis, init config, start daemon. | 2h |
| 5 | **Clean CLI help output** | Group commands like Ardent does (BRANCHES, SYNC, ADMIN). Add examples section. | 1h |

### Tier 2: Better developer experience (next sprint)

| # | Improvement | Why | Effort |
|---|------------|-----|--------|
| 6 | **`npm i -g mitosis-cli`** (or Homebrew) | The Ardent install path. Developers know `npm install`. | 4h — npm wrapper package + CI |
| 7 | **`mitosis branch create` auto-prints DSN prominently** | Right now it dumps JSON. Should print: `Branch "my-feature" created. Connect: mysql://root:xxx@host:4001` | 1h |
| 8 | **`branch info` command** | Separate from `branch connect`. Shows name, status, port, created, snapshot age. | 30m |
| 9 | **Nicer `branch list` table output** | `NAME  STATUS  PORT  CREATED` with color. Like Ardent's table. | 1h |
| 10 | **`--format` flag** | `--json`, `--table`, `--url` for all commands. Scriptable and human-friendly. | 2h |

### Tier 3: Production-ready (v1.1)

| # | Improvement | Why | Effort |
|---|------------|-----|--------|
| 11 | **Homebrew tap** | `brew install butterball04/tap/mitosis` | 2h |
| 12 | **Docker image for server** | `docker run -v /zfs:/mitosis butterball04/mitosis daemon` | 3h |
| 13 | **CloudFormation / Terraform module** | One-click infra provisioning for client AWS accounts | 1d |
| 14 | **Invite/token per developer** | Right now all devs share one token. Need per-user tokens at minimum. | 1d |
| 15 | **Web dashboard** | Branch list, status, metrics in a browser. | 1w |

---

## Ideal Client Onboarding (target state)

### Server setup (done by us, 5 minutes)

```bash
# SSH into client's EC2 instance
ssh ubuntu@<instance>

# One command installs everything
curl -sL https://get.mitosis.dev/install.sh | sudo bash -s -- \
  --source-host mydb.abc123.us-east-1.rds.amazonaws.com \
  --source-user mitosis_dump \
  --source-password "$DB_PASSWORD" \
  --advertise-address $(curl -s ifconfig.me) \
  --token "$API_TOKEN"

# Daemon is now running as a systemd service, initial sync starts automatically
```

### Developer setup (self-serve, 30 seconds)

```bash
# Install CLI
npm install -g mitosis-cli
# or: brew install butterball04/tap/mitosis
# or: curl -sL https://get.mitosis.dev/cli.sh | bash

# Connect to server (token shared via 1Password/Slack)
mitosis init --api-url http://<server>:8400 --token <token>

# Start working
mitosis branch create my-feature
# => Branch "my-feature" created in 2.3s
# => Connect: mysql://root:abc123@54.178.113.34:4001
# =>
# => Use this in your app's DATABASE_URL, or:
# =>   mitosis branch connect my-feature --shell

mitosis branch list
# => NAME          STATUS    PORT   CREATED
# => my-feature    running   4001   2 minutes ago
# => staging       running   4002   1 hour ago
```

---

## What We Can Ship Today

Without any code changes, we can immediately improve the onboarding by:

1. Creating a `scripts/install-server.sh` one-liner
2. Publishing the binary to a GitHub Release (even manually)
3. Writing a short client-facing README with copy-paste commands

The code changes (nicer output, flags on init, npm package) are small and can follow quickly.
