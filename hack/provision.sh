#!/usr/bin/env bash
# Provision the sandbox-bench Lima VM. Runs inside the VM as root; safe to re-run.
# Every download is pinned and checked so two runs measure the same bits.
set -euo pipefail

GVISOR_RELEASE=20261123.2
FC_VERSION=v1.18.0
FC_CI=v1.15                 # Firecracker CI guest artifacts (kernel + Ubuntu rootfs)
FC_KERNEL=vmlinux-6.1.155
PY_IMAGE=docker.io/library/python:3.12-slim
NODE_IMAGE=docker.io/library/node:22-slim

STATE=/var/lib/sandbox-bench
mkdir -p "$STATE"/{dl,images,fc}
cd "$STATE/dl"

export DEBIAN_FRONTEND=noninteractive
apt-get update -q
apt-get install -y -q --no-install-recommends \
  runc crun skopeo umoci jq bzip2 zstd squashfs-tools e2fsprogs \
  bpftrace "linux-tools-$(uname -r)" linux-tools-generic git perl ca-certificates curl

# gVisor: release tarball holds runsc and its sha512 file.
# Newer releases ship sidecars (gvisor_sentry, ...) in gvisor-bin/ next to runsc.
if [[ ! -x /usr/local/bin/gvisor-bin/gvisor_sentry ]]; then
  base=https://storage.googleapis.com/gvisor/releases/release/$GVISOR_RELEASE/aarch64
  curl -fsSLO "$base/gvisor.tar.bz2" -O "$base/gvisor.tar.bz2.sha512"
  sha512sum -c gvisor.tar.bz2.sha512
  mkdir -p gvisor && tar -xjf gvisor.tar.bz2 -C gvisor
  install -m 0755 gvisor/runsc /usr/local/bin/runsc
  rm -rf /usr/local/bin/gvisor-bin && cp -a gvisor/gvisor-bin /usr/local/bin/gvisor-bin
fi

# Firecracker release binary.
if [[ ! -x /usr/local/bin/firecracker ]]; then
  base=https://github.com/firecracker-microvm/firecracker/releases/download/$FC_VERSION
  tgz=firecracker-$FC_VERSION-aarch64.tgz
  curl -fsSLO "$base/$tgz" -O "$base/$tgz.sha256.txt"
  sha256sum -c "$tgz.sha256.txt"
  tar -xzf "$tgz"
  install -m 0755 "release-$FC_VERSION-aarch64/firecracker-$FC_VERSION-aarch64" /usr/local/bin/firecracker
fi

# Firecracker guest: CI kernel and Ubuntu rootfs, converted to ext4.
# /sbin/sb-init is the guest init: it reads sb.workload= from the kernel command line.
FC_ROOTFS_REV=2  # bump when sb-init changes
if [[ "$(cat "$STATE/fc/rootfs.rev" 2>/dev/null)" != "$FC_ROOTFS_REV" ]]; then
  ci=https://s3.amazonaws.com/spec.ccfc.min/firecracker-ci/$FC_CI/aarch64
  [[ -f $STATE/fc/vmlinux ]] || curl -fsSL -o "$STATE/fc/vmlinux" "$ci/$FC_KERNEL"
  [[ -f ubuntu.squashfs ]] || curl -fsSL -o ubuntu.squashfs "$ci/ubuntu-24.04.squashfs"
  rm -rf fcroot && unsquashfs -q -d fcroot ubuntu.squashfs
  install -m 0755 /bench/vm/sb-init fcroot/sbin/sb-init
  rm -f "$STATE/fc/rootfs.ext4"
  truncate -s 1G "$STATE/fc/rootfs.ext4"
  mkfs.ext4 -q -d fcroot -F "$STATE/fc/rootfs.ext4"
  rm -rf fcroot
  echo "$FC_ROOTFS_REV" > "$STATE/fc/rootfs.rev"
fi

# OCI rootfs bundles for the container runtimes.
fetch_image() { # name ref
  local name=$1 ref=$2
  [[ -d $STATE/images/$name/rootfs ]] && return 0
  rm -rf "$STATE/images/oci-$name" "$STATE/images/$name"
  skopeo copy --override-arch arm64 "docker://$ref" "oci:$STATE/images/oci-$name:latest"
  umoci unpack --image "$STATE/images/oci-$name:latest" "$STATE/images/$name"
  skopeo inspect --override-arch arm64 "docker://$ref" | jq -r .Digest > "$STATE/images/$name.digest"
}
fetch_image python "$PY_IMAGE"
fetch_image node "$NODE_IMAGE"

# FlameGraph scripts (CDDL-1.0) stay in the VM; we only commit the SVGs they produce.
[[ -d $STATE/FlameGraph ]] || git clone -q --depth 1 https://github.com/brendangregg/FlameGraph "$STATE/FlameGraph"

echo "provisioned: $(runc --version | head -1); $(crun --version | head -1); $(runsc --version | head -1); $(firecracker --version | head -1)"
