#!/bin/bash
set -euo pipefail

exec > /var/log/mitosis-setup.log 2>&1

echo "=== Installing dependencies ==="
apt-get update
apt-get install -y \
  zfsutils-linux \
  docker.io \
  mysql-client \
  mydumper \
  jq \
  curl

systemctl enable docker
systemctl start docker

echo "=== Waiting for EBS volume ==="
while [ ! -b ${ebs_device} ]; do
  echo "Waiting for ${ebs_device}..."
  sleep 2
done

echo "=== Setting up ZFS pool ==="
zpool create mitosis-pool ${ebs_device}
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

echo "=== Creating directories ==="
mkdir -p /mitosis/state
mkdir -p /mitosis/dump
mkdir -p /root/.mitosis

echo "=== Installing Go ==="
curl -fsSL https://go.dev/dl/go1.22.5.linux-arm64.tar.gz | tar -C /usr/local -xzf -
echo 'export PATH=$PATH:/usr/local/go/bin' >> /etc/profile.d/go.sh

echo "=== Setup complete ==="
zpool status mitosis-pool
touch /var/log/mitosis-setup-complete
