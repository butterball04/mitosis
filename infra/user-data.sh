#!/bin/bash
set -euo pipefail

exec > /var/log/mitosis-setup.log 2>&1

echo "=== Installing dependencies ==="
apt-get update
apt-get install -y \
  ca-certificates \
  zfsutils-linux \
  docker.io \
  mysql-client \
  mydumper \
  nvme-cli \
  jq \
  curl \
  awscli

systemctl enable docker
systemctl start docker

if ! systemctl list-unit-files amazon-ssm-agent.service >/dev/null 2>&1; then
  snap install amazon-ssm-agent --classic
fi
systemctl enable --now amazon-ssm-agent

echo "=== Waiting for EBS volume ==="
# On Nitro instances (t4g, m5, c5, etc.) EBS devices appear as /dev/nvmeXn1
# instead of /dev/xvdf. Resolve the actual block device path.
resolve_ebs_device() {
  local requested="$1"
  # If the requested device exists, use it directly
  if [ -b "$requested" ]; then
    echo "$requested"
    return
  fi
  # Look for NVMe devices and find the one that maps to the requested name
  for nvme in /dev/nvme[0-9]*n1; do
    [ -b "$nvme" ] || continue
    # Skip the root volume (has partitions)
    lsblk -n -o TYPE "$nvme" 2>/dev/null | grep -q part && continue
    # AWS exposes the requested block-device mapping through ebsnvme-id.
    local mapped
    mapped=$(ebsnvme-id -b "$nvme" 2>/dev/null || true)
    if [ "$mapped" = "$requested" ] || [ "$mapped" = "$(basename "$requested")" ]; then
      echo "$nvme"
      return
    fi
  done
  # Return the requested path and let the bounded wait fail safely. Never
  # guess by selecting the first unused disk.
  echo "$requested"
}

EBS_DEVICE=$(resolve_ebs_device "${ebs_device}")
echo "Resolved EBS device: $EBS_DEVICE (requested: ${ebs_device})"

TRIES=0
while [ ! -b "$EBS_DEVICE" ]; do
  TRIES=$((TRIES + 1))
  if [ "$TRIES" -gt 60 ]; then
    echo "ERROR: EBS volume $EBS_DEVICE not found after 120s"
    exit 1
  fi
  echo "Waiting for $EBS_DEVICE..."
  sleep 2
done

echo "=== Setting up ZFS pool ==="
if ! zpool list mitosis-pool >/dev/null 2>&1; then
  if zpool import 2>/dev/null | grep -q 'pool: mitosis-pool'; then
    zpool import mitosis-pool
  else
    if wipefs -n "$EBS_DEVICE" | grep -q .; then
      echo "ERROR: refusing to create ZFS pool on non-empty device $EBS_DEVICE"
      exit 1
    fi
    zpool create mitosis-pool "$EBS_DEVICE"
  fi
fi
zfs set compression=lz4 mitosis-pool
zfs set atime=off mitosis-pool

zfs list mitosis-pool/base >/dev/null 2>&1 || zfs create mitosis-pool/base
zfs set mountpoint=/mitosis/base mitosis-pool/base

zfs list mitosis-pool/branches >/dev/null 2>&1 || zfs create mitosis-pool/branches
zfs set mountpoint=/mitosis/branches mitosis-pool/branches

echo "=== Creating Docker network ==="
docker network create mitosis-net 2>/dev/null || true

echo "=== Pulling MySQL image ==="
docker pull mysql:8.0
docker tag mysql:8.0 mitosis/mysql:8.0

echo "=== Preparing data directories ==="
mkdir -p /mitosis/dump
mkdir -p /var/lib/mitosis

echo "=== Installing Mitosis ==="
curl -fsSL https://raw.githubusercontent.com/butterball04/mitosis/main/scripts/install.sh | \
  env VERSION="${mitosis_version}" INSTALL_DIR=/usr/local/bin sh

echo "=== Setup complete ==="
zpool status mitosis-pool
touch /var/log/mitosis-setup-complete
