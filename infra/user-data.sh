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
  jq \
  curl

systemctl enable docker
systemctl start docker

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
    # Check if this NVMe device maps to the requested EBS device
    local serial
    serial=$(nvme id-ctrl "$nvme" 2>/dev/null | grep -o 'vol[^ ]*' || true)
    # Also check the symlink in /dev/disk/by-id/
    local link_target
    link_target=$(readlink -f "/dev/disk/by-id/nvme-Amazon_Elastic_Block_Store_$(echo "$requested" | sed 's|/dev/||')" 2>/dev/null || true)
    if [ "$link_target" = "$nvme" ]; then
      echo "$nvme"
      return
    fi
    # Fallback: use the first non-root NVMe disk (no partitions)
    if ! lsblk -n "$nvme" 2>/dev/null | grep -q part; then
      echo "$nvme"
      return
    fi
  done
  # Last resort: return original and let the wait loop handle it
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
zpool create mitosis-pool "$EBS_DEVICE"
zfs set compression=lz4 mitosis-pool
zfs set atime=off mitosis-pool

zfs create mitosis-pool/base
zfs set mountpoint=/mitosis/base mitosis-pool/base

zfs create mitosis-pool/branches
zfs set mountpoint=/mitosis/branches mitosis-pool/branches

echo "=== Creating Docker network ==="
docker network create mitosis-net 2>/dev/null || true

echo "=== Pulling MySQL image ==="
docker pull mysql:8.0
docker tag mysql:8.0 mitosis/mysql:8.0

echo "=== Preparing data directories ==="
mkdir -p /mitosis/dump
mkdir -p /var/lib/mitosis

echo "=== Setup complete ==="
zpool status mitosis-pool
touch /var/log/mitosis-setup-complete
