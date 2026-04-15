# mitosis Product Strategy

> How to turn mitosis from a self-hosted database branching appliance into an open-core product with a managed BYOC offering.

## 1. Thesis

`mitosis` should become "git-style database branches for real production data" for the two most important open-source relational engines in the target market:

- v1: AWS RDS / Aurora MySQL
- v2: AWS RDS / Aurora PostgreSQL

with two clear ways to consume it:

- Open source for teams that want to run the full data plane themselves.
- Managed BYOC for teams that want the workflow, governance, and team features without giving up control of compute and data locality.

The core insight is that the current repo already contains a credible OSS kernel:

- A CLI that talks to a remote daemon.
- A branch manager that owns lifecycle and port allocation.
- A data plane built from ZFS clones plus per-branch MySQL containers.
- Terraform and host setup scripts for a single EC2 branch host.

That makes `mitosis` well suited to an open-core split where the branch engine stays open and the control plane becomes the commercial product.

The connector strategy should be deliberate:

- Support MySQL first because that is what the current implementation is built around.
- Add PostgreSQL second because it meaningfully expands market coverage.
- Design connectors and engine integrations so future engines can be added without rewriting the control plane.

## 2. Current State

Today, the project is best understood as a self-hosted branch appliance for Aurora/RDS MySQL on a single EC2 host:

- CLI and daemon are in the same binary.
- The daemon exposes a small REST API protected by one bearer token.
- Branches are created from the latest ZFS snapshot and exposed on per-branch MySQL ports.
- Suspend and resume already exist.
- Infrastructure is AWS-first and host-centric.

The main gap between today's implementation and a productized offering is not the branching concept. It is the missing operational and collaboration layer:

- No orgs, projects, users, teams, or RBAC.
- No TLS on the daemon API.
- No secrets management.
- No audit trail.
- No hosted control plane.
- No customer-safe onboarding workflow.
- No reliable "connect from anywhere" story yet.
- No clear distinction between "core engine" and "managed platform".
- No connector abstraction strong enough to make additional engines easy.

This is good news. It means the right next move is packaging and hardening, not a total rewrite.

## 3. Product Lines

Build three offerings over time.

### 3.1 Mitosis OSS

Audience:

- Individual developers
- Small teams
- Infra-heavy teams that prefer self-hosting
- Security-conscious teams that want full control

Promise:

- Run your own database branching plane on your own infrastructure.
- Use the CLI, API, and agent integrations locally or inside your company network.

What it includes:

- Branch creation, list, connect, delete, suspend, resume
- Sync and snapshot management
- Replication from source into the base dataset
- Connector framework for engine-specific integrations
- Per-branch credentials
- TLS and secure local config handling
- Basic observability
- Basic masking hooks
- SSH tunnel or VPN-friendly connectivity
- MCP/agent workflow support

### 3.2 Mitosis Cloud BYOC

Audience:

- Mid-sized engineering teams
- Enterprises with strict data residency or compliance needs
- Teams that want managed workflows without giving up control of compute

Promise:

- Keep branch hosts and data inside your AWS account.
- Let Mitosis manage identity, workflows, policies, visibility, and upgrades.

What it includes:

- Hosted control plane
- Team management
- SSO and SCIM later
- RBAC and project scoping
- Audit logs
- Branch policies and retention rules
- Managed agent enrollment
- Centralized usage and billing
- Fleet health, alerts, and upgrade orchestration

### 3.3 Mitosis Cloud Hosted

Audience:

- Teams that want the fastest possible setup
- Smaller companies without infra appetite

Promise:

- Fully managed branch infrastructure run by Mitosis.

This should come after BYOC, not before. BYOC gets you to revenue faster with less operational burden and aligns better with production-data concerns.

## 4. Product Boundary

The open-core split should be based on control plane versus data plane.

Keep open:

- Branch engine
- Daemon or agent
- CLI
- Connector SDK or connector interfaces
- Sync and replication
- Snapshot and quota logic
- Connection and tunnel workflow
- Local metrics endpoint
- Masking extension points
- MCP server and core agent tooling

Sell as managed:

- Organizations and projects
- Team invites and member lifecycle
- SSO, SCIM, and enterprise identity
- RBAC and policy enforcement
- Hosted audit logs
- Central branch inventory across environments
- Fleet health dashboard
- Billing, quotas, usage accounting
- Managed upgrades and support workflows

Do not paywall foundational security:

- TLS
- Per-branch passwords
- Secrets handling
- Safe defaults for branch auth
- Basic observability

Those are table stakes for a credible OSS project.

## 5. Connector Strategy

`mitosis` should support multiple engines through connectors, but roll them out in a controlled order.

### 5.1 Why Connectors

Connectors are the right abstraction for this product because each engine requires engine-specific behavior across:

- Source connectivity and validation
- Dump and restore tooling
- Replication setup
- Branch runtime configuration
- Health checks
- Auth and connection string generation
- Query guardrails and masking behavior

If these concerns remain mixed into one shared implementation, every new engine will become a partial fork of the codebase. The goal is to keep the control plane generic and push engine-specific behavior behind stable connector interfaces.

### 5.2 Versioned Connector Plan

The product plan should be explicit:

- `v1`: AWS RDS / Aurora MySQL only
- `v2`: add AWS RDS / Aurora PostgreSQL

This means the commercial and architectural messaging should say:

- The platform is connector-based from day one.
- The shipped connector set is intentionally narrow at first.
- PostgreSQL is the next connector, not a vague future possibility.

### 5.3 Connector Design Goals

Build connectors so new integrations can be added later with bounded effort.

The connector layer should own:

- engine identification
- config schema and validation
- source capability checks
- sync bootstrap
- replication lifecycle
- snapshot compatibility rules
- branch container or runtime startup
- readiness checks
- connection info formatting
- optional masking hooks

The platform layer should remain engine-agnostic:

- organizations
- projects
- environments
- agents
- branch policies
- audit events
- billing and usage
- RBAC
- UI and hosted APIs

### 5.4 Initial Connector Scope

Do not over-expand the first connector matrix.

Target sequence:

1. AWS RDS / Aurora MySQL
2. AWS RDS / Aurora PostgreSQL
3. Only after those are strong, consider self-hosted Postgres, Neon, Supabase, or other engines

This keeps the roadmap aligned with real customer coverage while limiting operational and architectural sprawl.

## 6. Target Architecture

### 6.1 OSS Architecture

In OSS, the user runs everything in one environment:

`CLI -> local or remote mitosis agent -> branch runtime + storage plane -> source DB`

The current daemon can evolve into a clearer "agent" role:

- Own local branch operations
- Own sync and replication
- Expose a stable local API
- Optionally expose MCP tools

### 6.2 Cloud BYOC Architecture

In Cloud BYOC, split responsibilities cleanly:

- `Mitosis Cloud`
  - auth
  - orgs/projects
  - UI
  - audit log
  - policy engine
  - usage metering
  - hosted API for CLI and web app
- `Customer VPC`
  - mitosis agent
  - branch host runtime
  - ZFS pool
  - engine-specific branch runtimes
  - source database connectivity

Recommended connectivity model:

- The agent establishes an outbound, mutually authenticated control channel to Mitosis Cloud.
- The cloud control plane sends signed desired-state operations.
- The agent executes local data-plane actions and reports status back.

This is much better than exposing the branch host directly to the public internet.

### 6.3 Cloud Hosted Architecture

This is the same control plane as BYOC, but the branch hosts run in Mitosis-owned infrastructure. It should reuse the same agent abstraction so the hosted and BYOC products share most of the code.

## 7. Canonical Resources

Start naming product concepts now. These should exist in both docs and APIs:

- `organization`
- `project`
- `environment`
- `connector`
- `agent`
- `branch-host`
- `branch`
- `snapshot`
- `policy`
- `identity`
- `audit-event`

Suggested semantics:

- An `organization` owns users and billing.
- A `project` groups connectors and branch policies.
- An `environment` represents a source database plus branching config.
- A `connector` stores the source type and connectivity contract.
- An `agent` is the installed data-plane process.
- A `branch-host` is a capacity unit managed by an agent.
- A `branch` is the user-facing copy of a database state.

These abstractions matter because the current code is host-centric; the product needs to become customer- and environment-centric.

Add connector-facing resources over time as needed:

- `connector-type`
- `engine-capability`
- `engine-version-policy`

These will help the API express which environments support which operations as Postgres is added and future connectors arrive.

## 8. Feature Matrix

| Capability | OSS | Cloud BYOC | Cloud Hosted |
|---|---|---|---|
| Branch create/list/delete | Yes | Yes | Yes |
| Suspend/resume | Yes | Yes | Yes |
| Snapshot and replication | Yes | Yes | Yes |
| CLI and MCP | Yes | Yes | Yes |
| Connector framework | Yes | Yes | Yes |
| MySQL connector | v1 | Yes | Yes |
| PostgreSQL connector | v2 | v2 | v2 |
| Self-hosted API | Yes | Agent only | Agent only |
| Per-branch credentials | Yes | Yes | Yes |
| TLS and secure config | Yes | Yes | Yes |
| Metrics endpoint | Yes | Yes | Yes |
| Team management | No | Yes | Yes |
| SSO / enterprise auth | No | Yes | Yes |
| RBAC and project scoping | No | Yes | Yes |
| Audit logs | Basic local logs | Yes | Yes |
| Hosted web UI | No | Yes | Yes |
| Usage metering | No | Yes | Yes |
| Managed upgrades | No | Yes | Yes |
| Billing | No | Yes | Yes |

## 9. Roadmap

The safest path is to productize the core first, then add the managed control plane.

### Phase 1: Credible OSS v1

Goal:

- Make `mitosis` safe and trustworthy enough that people would actually adopt it as infrastructure.

Must ship:

- Connector abstraction for future engines
- Per-branch random credentials instead of empty root passwords
- TLS for daemon API
- Secrets via env refs or AWS Secrets Manager integration
- Real replication path, not just dump-and-load
- `connect_host` override and first-class SSH tunnel flow
- Stable snapshot naming and state migrations
- Basic Prometheus metrics
- Better sync progress reporting
- Accurate docs and implemented CLI surface

Connector scope:

- Ship only AWS RDS / Aurora MySQL in v1
- Do the abstraction work now so PostgreSQL can be added without control-plane rewrites

Exit criteria:

- A team can install `mitosis`, connect to Aurora/RDS MySQL, create branches safely, and let developers or coding agents use them without custom hand-holding.

### Phase 2: Prepare the Agent Boundary

Goal:

- Refactor the single daemon into a reusable data-plane agent.

Work:

- Separate local branch engine interfaces from public API presentation
- Separate connector interfaces from shared branch lifecycle orchestration
- Add explicit agent registration and identity
- Define remote operation model: create branch, delete branch, sync, rotate creds, collect health
- Add persistent local event reporting
- Make local state more migration-friendly and less ad hoc
- Introduce basic policy hooks around branch TTL, max branches, and quotas

Exit criteria:

- The agent can operate either standalone or under a remote control plane without branching logic changes.

### Phase 3: PostgreSQL Connector (v2)

Goal:

- Add AWS RDS / Aurora PostgreSQL as the second flagship connector.

Must ship:

- PostgreSQL connector config and validation
- PostgreSQL sync bootstrap path
- PostgreSQL replication strategy
- PostgreSQL branch runtime behavior
- PostgreSQL-specific health and readiness checks
- Connection formatting and guardrails for PostgreSQL branches
- Documentation and examples for both supported connectors

Exit criteria:

- A customer can create and use PostgreSQL branches with the same product surface and similar operational expectations as MySQL.

### Phase 4: Cloud BYOC MVP

Goal:

- Sell a managed version without hosting customer data plane.

Must ship:

- Hosted auth
- Organizations, projects, and member invites
- Agent enrollment flow
- Hosted API and minimal web UI
- Branch inventory across environments
- RBAC for create/delete/view
- Audit log for branch actions
- Usage metering
- Policy management for retention and quotas

Nice to have:

- Slack alerts
- Approval flows for production-derived environments
- Managed rollout of agent updates

Exit criteria:

- A customer can install an agent in their VPC, connect it to Mitosis Cloud, invite teammates, and use database branches without touching daemon config files directly.

### Phase 5: Enterprise and Hosted Expansion

Goal:

- Deepen monetization and widen addressable market.

Work:

- SSO and SCIM
- Fine-grained RBAC
- Data masking policy packs
- Backup and disaster recovery workflows
- Multi-host capacity management
- Hosted compute option
- Additional engines later if demand is strong

## 10. Commercial Positioning

The cleanest positioning is:

- `Mitosis OSS`: "Bring your own compute and run database branching yourself."
- `Mitosis Cloud BYOC`: "Keep compute and data in your cloud, but let us manage the control plane."
- `Mitosis Cloud Hosted`: "We run everything."

This mirrors how buyers think about trust:

- Do I trust the product?
- Do I trust the company with my data?
- Do I want to run infra myself?

BYOC lets you answer those in the most enterprise-friendly order.

## 11. What Not to Do

- Do not split too early into many SKUs.
- Do not hide core reliability or security features behind the managed plan.
- Do not build many connectors at once.
- Do not start PostgreSQL before the connector abstraction is credible.
- Do not build a big web app before the agent boundary is clear.
- Do not let docs promise features that are not implemented.

## 12. Near-Term Repo Plan

Translate this strategy into repository workstreams.

### Workstream A: Core hardening

- connector abstraction
- branch credentials
- TLS
- secrets handling
- replication
- metrics
- state migrations
- connect/tunnel UX

### Workstream B: Product surface cleanup

- align README and docs with actual CLI behavior
- implement or remove `init`
- implement or defer MCP explicitly
- define stable API resources and terminology

### Workstream C: Agent architecture

- rename or reframe daemon as agent in docs and code
- isolate local engine from transport layer
- add agent identity and event reporting primitives

### Workstream D: Cloud control plane design

- auth model
- org/project model
- hosted API contract
- agent enrollment flow
- RBAC and audit event schema

### Workstream E: PostgreSQL connector readiness

- decide PostgreSQL replication approach
- define PostgreSQL branch runtime contract
- design connector capability matrix
- identify shared versus engine-specific APIs
- prepare docs and examples for dual-connector support

## 13. Proposed North Star

If this goes well, the future user story should be:

1. Connect a production-like MySQL environment once.
2. Create a branch in seconds from CLI, UI, or agent tooling.
3. Share that branch with the right teammates or agents.
4. Enforce policies around retention, masking, and access automatically.
5. Keep the data plane where the customer wants it.

That is the product shape to optimize for.
