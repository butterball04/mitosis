# Security Policy

## Supported versions

Security fixes are provided for the latest tagged release. Mitosis is
pre-1.0 software and operators should review release notes before upgrading.

## Reporting a vulnerability

Do not open a public issue for a suspected vulnerability or exposed secret.
Use GitHub's private vulnerability reporting for this repository. Include the
affected version, reproduction steps, impact, and any suggested mitigation.

## Deployment boundary

Mitosis branches can contain sensitive source data. Deploy the daemon and
database listeners on private networks, use least-privilege source accounts,
encrypt EBS volumes, restrict host access, and configure data masking suitable
for your organization. Host-root or decrypted-volume compromise can expose
branch data and recoverable branch credentials.
