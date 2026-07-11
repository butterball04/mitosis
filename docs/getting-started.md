# Production-safe getting started

This guide starts with a clean clone and an existing AWS MySQL source. It keeps
the branch host private, never gives source credentials to developers, and
separates read-only checks from DBA-approved changes.

The recommended first run uses an approved restored snapshot or read-only
replica. Using a writable production source requires explicit DBA approval and
the `preflight --allow-writer` override.

## 1. Prerequisites

Local operator machine:

- Git and Go 1.25+
- Terraform 1.0+
- AWS CLI and Session Manager plugin
- AWS permissions for the resources in `infra/`

Existing AWS resources and decisions:

- VPC and private subnet
- RDS/Aurora security group
- approved MySQL source endpoint
- organization-approved source CA certificate
- three SSM SecureStrings: dump password, replication password, and API token
- a DBA-approved MySQL account host scope for the branch host

Do not paste secret values into shell flags or this repository.

## 2. Clone and verify

```bash
git clone https://github.com/butterball04/mitosis.git
cd mitosis
go build -o ./bin/mitosis ./cmd/mitosis
./scripts/release-gate.sh
```

## 3. Plan the private branch host

```bash
cp infra/terraform.tfvars.example infra/terraform.tfvars
$EDITOR infra/terraform.tfvars
```

For the default private SSM deployment, keep:

```hcl
associate_public_ip = false
allowed_cidrs       = []
ssh_cidrs           = []

source_security_group_id = "sg-source-database"
secret_parameter_arns = [
  "arn:aws:ssm:REGION:ACCOUNT:parameter/mitosis/prod/dump-password",
  "arn:aws:ssm:REGION:ACCOUNT:parameter/mitosis/prod/repl-password",
  "arn:aws:ssm:REGION:ACCOUNT:parameter/mitosis/prod/api-token",
]
```

Review before applying:

```bash
terraform -chdir=infra init
terraform -chdir=infra plan -out=mitosis.tfplan
terraform -chdir=infra show mitosis.tfplan
terraform -chdir=infra apply mitosis.tfplan
```

This creates the EC2 host, encrypted EBS volume, ZFS pool, SSM role, and a
security-group rule allowing MySQL only from the Mitosis host.

## 4. Initialize the host through SSM

Use the `ssm_session_command` Terraform output:

```bash
$(terraform -chdir=infra output -raw ssm_session_command)
```

On the branch host:

```bash
sudo mitosis admin host init --data-dir /var/lib/mitosis
sudo mitosis admin health --config /var/lib/mitosis/server.yaml
```

`admin health` exits nonzero if Docker, ZFS, mydumper, myloader, or the server
configuration is not ready.

Place the approved source CA on the branch host, for example at
`/var/lib/mitosis/source-ca.pem`.

## 5. Generate DBA-reviewed grants

This command prints SQL and does not connect to MySQL:

```bash
mitosis admin source grants --host-pattern '<approved-host-scope>' \
  > mitosis-grants.sql
```

The DBA reviews the exact privileges, replaces `<DUMP_PASSWORD>` and
`<REPLICATION_PASSWORD>` through the organization's secret workflow, and
executes the SQL. Mitosis does not need a source admin credential.

The legacy `admin connector add` provisioning wizard is fail-closed unless
`--provision-source-users` is explicitly supplied. It is not recommended for
production.

## 6. Run read-only preflight

Validate each existing source identity. These commands execute only `SELECT`
and `SHOW GRANTS` with TLS identity verification:

```bash
mitosis admin source preflight \
  --role dump \
  --source-host '<approved-source-endpoint>' \
  --source-user mitosis_dump \
  --password-aws-ssm 'arn:aws:ssm:REGION:ACCOUNT:parameter/mitosis/prod/dump-password' \
  --ssl-ca /var/lib/mitosis/source-ca.pem

mitosis admin source preflight \
  --role replication \
  --source-host '<approved-source-endpoint>' \
  --source-user mitosis_repl \
  --password-aws-ssm 'arn:aws:ssm:REGION:ACCOUNT:parameter/mitosis/prod/repl-password' \
  --ssl-ca /var/lib/mitosis/source-ca.pem
```

The gate requires:

- successful TLS `VERIFY_IDENTITY` connection;
- read-only source unless `--allow-writer` is explicitly approved;
- binary logging enabled, `ROW` format, and GTID mode `ON`;
- the required grants for the selected role.

## 7. Configure references without editing YAML

```bash
sudo mitosis --config /var/lib/mitosis/server.yaml admin source configure \
  --source-host '<approved-source-endpoint>' \
  --ssl-ca /var/lib/mitosis/source-ca.pem \
  --dump-password-aws-ssm 'arn:aws:ssm:REGION:ACCOUNT:parameter/mitosis/prod/dump-password' \
  --replication-password-aws-ssm 'arn:aws:ssm:REGION:ACCOUNT:parameter/mitosis/prod/repl-password' \
  --api-token-aws-ssm 'arn:aws:ssm:REGION:ACCOUNT:parameter/mitosis/prod/api-token'
```

This atomically updates `server.yaml` with `0600` permissions. It stores only
secret references and executes no source SQL.

## 8. Plan sync impact

```bash
sudo mitosis --config /var/lib/mitosis/server.yaml admin sync plan
```

The plan is read-only and reports schema/table count, estimated source bytes,
configured source-read concurrency, duration at the stated throughput
assumption, the 3x storage recommendation, current ZFS availability, and
whether capacity is ready. It does not start sync.

## 9. Start the daemon

```bash
sudo mitosis admin host install-service --data-dir /var/lib/mitosis
sudo systemctl daemon-reload
sudo systemctl enable --now mitosis
sudo systemctl status mitosis
```

Create a local operator client on the host:

```bash
sudo mitosis admin client bundle \
  --api-url https://127.0.0.1:8400 \
  --token-aws-ssm 'arn:aws:ssm:REGION:ACCOUNT:parameter/mitosis/prod/api-token' \
  --ca-cert /var/lib/mitosis/tls/ca.pem \
  --transport direct \
  --output /var/lib/mitosis/operator.bundle.yaml

sudo mitosis --config /var/lib/mitosis/operator-client.yaml configure \
  --bundle /var/lib/mitosis/operator.bundle.yaml
```

## 10. Start the reviewed sync

The API is not called without `--confirm`:

```bash
sudo mitosis --config /var/lib/mitosis/operator-client.yaml \
  admin sync init --confirm --background

sudo mitosis --config /var/lib/mitosis/operator-client.yaml \
  admin sync status
```

Wait for phase `ready` before creating branches.

## 11. Generate a developer bundle

For SSM, developers first open the API tunnel using the Terraform output:

```bash
terraform -chdir=infra output -raw ssm_api_tunnel_command
```

Run the printed command in a dedicated terminal. Then generate a bundle whose
API URL points at that local port and whose branch connections also use SSM:

```bash
mitosis admin client bundle \
  --api-url https://127.0.0.1:18400 \
  --token-aws-ssm 'arn:aws:ssm:REGION:ACCOUNT:parameter/mitosis/prod/api-token' \
  --ca-cert /var/lib/mitosis/tls/ca.pem \
  --transport ssm \
  --instance-id '<terraform instance_id>' \
  --aws-region '<aws region>' \
  --output developer.bundle.yaml
```

Transfer the non-secret bundle through your approved internal channel. It
contains the CA certificate, connection settings, and a secret reference—not
the API token value. Developers need permission to resolve that token reference.

On a clean developer machine:

```bash
mitosis configure --bundle developer.bundle.yaml
mitosis status
mitosis create agent-demo --ttl 1h
mitosis exec agent-demo --env DATABASE_URL -- npm test
mitosis delete agent-demo
```

Use `--delete-on-exit` with `mitosis exec` for agent and CI cleanup.

## 12. Teardown

Delete branches first, then review the infrastructure destroy plan:

```bash
terraform -chdir=infra plan -destroy
terraform -chdir=infra destroy
```

See [troubleshooting.md](troubleshooting.md) for recovery guidance.
