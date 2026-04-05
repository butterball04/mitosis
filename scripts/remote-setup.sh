#!/bin/bash
set -euo pipefail
exec > /var/log/mitosis-remote-setup.log 2>&1

echo "=== Killing stuck user-data if any ==="
pkill -f "Waiting for" 2>/dev/null || true

echo "=== Checking dependencies ==="
which zfs || apt-get install -y zfsutils-linux
which docker || (apt-get install -y docker.io && systemctl enable docker && systemctl start docker)
which mydumper || apt-get install -y mydumper

echo "=== Setting up ZFS pool ==="
if ! zpool list mitosis-pool 2>/dev/null; then
    zpool create mitosis-pool /dev/nvme1n1
fi
zfs set compression=lz4 mitosis-pool
zfs set atime=off mitosis-pool

if ! zfs list mitosis-pool/base 2>/dev/null; then
    zfs create mitosis-pool/base
    zfs set mountpoint=/mitosis/base mitosis-pool/base
fi

if ! zfs list mitosis-pool/branches 2>/dev/null; then
    zfs create mitosis-pool/branches
    zfs set mountpoint=/mitosis/branches mitosis-pool/branches
fi

echo "=== Docker setup ==="
docker network create mitosis-net 2>/dev/null || true
docker pull mysql:8.0
docker tag mysql:8.0 mitosis/mysql:8.0

echo "=== Directories ==="
mkdir -p /mitosis/state /mitosis/dump /root/.mitosis

echo "=== Installing mitosis binary ==="
cp /tmp/mitosis /usr/local/bin/mitosis
chmod +x /usr/local/bin/mitosis

echo "=== Verifying ==="
zpool status mitosis-pool
docker images | grep mysql
mitosis --help

echo "=== SETUP COMPLETE ==="
touch /var/log/mitosis-setup-complete
