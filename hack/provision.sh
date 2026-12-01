#!/usr/bin/env bash
# Provision the sandbox-bench Lima VM. Runs inside the VM as root; safe to re-run.
# Every download is pinned and checked so two runs measure the same bits.
# Downloads stay at <file>.part until their checksum matches. Every other step builds in a temp
# path, renames the result into place, then writes a stamp ($STATE/stamps/<step>, holding its pin).
# So a run cut off halfway is redone on the next run, not trusted.
set -euo pipefail

GVISOR_RELEASE=20261123.2
GVISOR_SHA512=d2dc0e7456f80d47e52fdc6f84b820fb50f3c44c137e9e48b37ed692680b6dddc3335e8cbf65b5bc5851aa75e9da410b7b1cd21a5be402714456a23d070bd757
FC_VERSION=v1.18.0
FC_SHA256=2a6130ff0338901ff9d7fbd73ce046c6b1c6123889dc84a34d678aa53bd0c0c2
FC_CI=v1.15                 # Firecracker CI guest artifacts (kernel + Ubuntu rootfs)
FC_KERNEL=vmlinux-6.1.155
FC_KERNEL_SHA256=e3544b10603acbf3db492cb52e000d22ba202cb4b63b9add027565683e11c591
# The CI bucket can replace ubuntu-24.04.squashfs under the same name, so its sum is the pin.
FC_SQUASHFS_SHA256=0efb6a3ff2982baa6ca7e3d940966516ba7ddd2df5deb3e6c2161d369a15d608
# Images are pulled by the digests results/2026-11-29-m5-nested/env.json recorded for these tags.
PY_IMAGE=docker.io/library/python@sha256:5b5fe805d367f8f5a359ded6ab2652b7f9a206453ee6ee789c0045ba6ec15016 # python:3.12-slim
NODE_IMAGE=docker.io/library/node@sha256:be979e5523c76fa4d5ca4ebd3099078f220aa47ec39c48ad5b5df9314debd6eb # node:22-slim
FLAMEGRAPH_COMMIT=41fee1f99f9276008b7cd112fca19dc3ea84ac32
# runc and crun are measured, so apt installs these exact versions and holds them.
# If the archive drops a pinned version, apt-get fails here: choose the new pin on purpose.
RUNC_VERSION=1.3.4-0ubuntu1~24.04.1
CRUN_VERSION=1.14.1-1

STATE=/var/lib/sandbox-bench
BIN=/usr/local/bin
SB_INIT=/bench/vm/sb-init
SB_AGENT=/bench/bin/sb-agent-linux-arm64 # the guest agent, built on the Mac
SB_GETPPID=/bench/bin/sb-getppid-linux-arm64 # the getppid workload's init, built on the Mac

# digest <sha256sum|sha512sum> <file>: print the file's checksum.
digest() { local s; s=$("$1" "$2") && echo "${s%% *}"; }

# verify <sha256sum|sha512sum> <file> <sum>: fail unless the file has the pinned checksum.
verify() {
  local got
  got=$(digest "$1" "$2") || return 1
  [[ $got == "$3" ]] && return 0
  echo "$2: $1 is $got, pinned $3" >&2
  return 1
}

# fetch <url> <dest> <sha256sum|sha512sum> <sum>: download to <dest>.part, verify it, then rename,
# so a partial or wrong download never sits at <dest>. A <dest> that already verifies is kept.
fetch() {
  if [[ -f $2 ]] && verify "$3" "$2" "$4" 2>/dev/null; then return 0; fi
  curl -fsSL -o "$2.part" "$1"
  verify "$3" "$2.part" "$4"
  mv -f "$2.part" "$2"
}

# A step drops its stamp before it changes anything and writes it last.
stamped() { [[ -f $STATE/stamps/$1 && $(<"$STATE/stamps/$1") == "$2" ]]; }
stamp() { printf '%s\n' "$2" > "$STATE/stamps/$1"; }
unstamp() { rm -f "$STATE/stamps/$1"; }

# fresh <dir>: an empty directory, whatever an earlier run left there.
fresh() { rm -rf "$1"; mkdir -p "$1"; }

# version_is <line> <command...>: true if the command runs and its first output line is <line>.
version_is() {
  local want=$1 out
  shift
  out=$("$@" 2>/dev/null) || return 1
  [[ ${out%%$'\n'*} == "$want" ]]
}

# install_bin <file> <name>: install into $BIN with one rename, so $BIN/<name> is never half-written.
install_bin() {
  install -m 0755 "$1" "$BIN/.$2.new"
  mv -f "$BIN/.$2.new" "$BIN/$2"
}

# Background upgrades must not run during measurements: they cost CPU, disk and page cache, and can
# replace runc, crun or the kernel in the middle of a matrix. So provisioning stops and masks the apt
# timers and unattended-upgrades, and holds snap refreshes. They stay off; unmask them to patch the VM.
stop_upgrades() {
  systemctl mask --now apt-daily.timer apt-daily-upgrade.timer apt-daily.service apt-daily-upgrade.service \
    unattended-upgrades.service motd-news.timer
  if command -v snap >/dev/null; then snap refresh --hold || echo "provision: snap refreshes not held" >&2; fi
}

install_packages() {
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -q
  # The allow flags let a re-run move runc and crun back to their pins.
  apt-get install -y -q --no-install-recommends --allow-downgrades --allow-change-held-packages \
    "runc=$RUNC_VERSION" "crun=$CRUN_VERSION" skopeo umoci jq bzip2 zstd squashfs-tools e2fsprogs \
    bpftrace "linux-tools-$(uname -r)" linux-tools-generic git perl ca-certificates curl
  apt-mark hold runc crun
}

# gVisor: the release tarball holds runsc; its sha512 is pinned above.
# Newer releases ship sidecars (gvisor_sentry, ...) in gvisor-bin/ next to runsc.
install_gvisor() {
  local tmp=$STATE/dl/gvisor
  if stamped gvisor "$GVISOR_RELEASE" && [[ -x $BIN/gvisor-bin/gvisor_sentry ]] &&
    version_is "runsc version release-$GVISOR_RELEASE" "$BIN/runsc" --version; then
    return 0
  fi
  unstamp gvisor
  fresh "$tmp"
  fetch "https://storage.googleapis.com/gvisor/releases/release/$GVISOR_RELEASE/aarch64/gvisor.tar.bz2" \
    "$tmp/gvisor.tar.bz2" sha512sum "$GVISOR_SHA512"
  tar -xjf "$tmp/gvisor.tar.bz2" -C "$tmp"
  install_bin "$tmp/runsc" runsc
  rm -rf "$BIN/gvisor-bin"
  mv "$tmp/gvisor-bin" "$BIN/gvisor-bin"
  rm -rf "$tmp"
  stamp gvisor "$GVISOR_RELEASE"
}

# Firecracker release binary.
install_firecracker() {
  local tmp=$STATE/dl/firecracker tgz=firecracker-$FC_VERSION-aarch64.tgz
  if stamped firecracker "$FC_VERSION" && version_is "Firecracker $FC_VERSION" "$BIN/firecracker" --version; then
    return 0
  fi
  unstamp firecracker
  fresh "$tmp"
  fetch "https://github.com/firecracker-microvm/firecracker/releases/download/$FC_VERSION/$tgz" "$tmp/$tgz" \
    sha256sum "$FC_SHA256"
  tar -xzf "$tmp/$tgz" -C "$tmp"
  install_bin "$tmp/release-$FC_VERSION-aarch64/firecracker-$FC_VERSION-aarch64" firecracker
  rm -rf "$tmp"
  stamp firecracker "$FC_VERSION"
}

# Firecracker guest: CI kernel and Ubuntu rootfs, converted to ext4.
# /sbin/sb-init is the guest init: it reads sb.workload= from the kernel command line.
# /sbin/sb-agent is the agent that the firecracker-vsock runtimes talk to.
install_fc_guest() {
  local ci=https://s3.amazonaws.com/spec.ccfc.min/firecracker-ci/$FC_CI/aarch64 tmp=$STATE/dl/fcroot pin
  fetch "$ci/$FC_KERNEL" "$STATE/fc/vmlinux" sha256sum "$FC_KERNEL_SHA256"
  # The rootfs is rebuilt whenever the squashfs pin, vm/sb-init or the agent changes.
  pin="squashfs $FC_SQUASHFS_SHA256 sb-init $(digest sha256sum "$SB_INIT") sb-agent $(digest sha256sum "$SB_AGENT")"
  if stamped fc-rootfs "$pin" && [[ -f $STATE/fc/rootfs.ext4 ]]; then return 0; fi
  unstamp fc-rootfs
  fetch "$ci/ubuntu-24.04.squashfs" "$STATE/dl/ubuntu.squashfs" sha256sum "$FC_SQUASHFS_SHA256"
  fresh "$tmp"
  unsquashfs -q -d "$tmp/root" "$STATE/dl/ubuntu.squashfs"
  install -m 0755 "$SB_INIT" "$tmp/root/sbin/sb-init"
  install -m 0755 "$SB_AGENT" "$tmp/root/sbin/sb-agent"
  truncate -s 1G "$tmp/rootfs.ext4"
  mkfs.ext4 -q -d "$tmp/root" -F "$tmp/rootfs.ext4"
  mv -f "$tmp/rootfs.ext4" "$STATE/fc/rootfs.ext4"
  rm -rf "$tmp"
  stamp fc-rootfs "$pin"
}

# OCI rootfs bundles for the container runtimes, pulled by digest. skopeo checks every manifest
# and layer against it, so a moved tag cannot change what is unpacked.
fetch_image() { # name ref
  local name=$1 ref=$2 tmp=$STATE/images/.tmp-$1
  if stamped "image-$name" "$ref" && [[ -d $STATE/images/$name/rootfs ]]; then return 0; fi
  unstamp "image-$name"
  fresh "$tmp"
  skopeo copy --override-arch arm64 "docker://$ref" "oci:$tmp/oci:latest"
  umoci unpack --image "$tmp/oci:latest" "$tmp/bundle"
  rm -rf "$STATE/images/oci-$name" "$STATE/images/$name" "$STATE/images/$name.digest"
  mv "$tmp/oci" "$STATE/images/oci-$name"
  mv "$tmp/bundle" "$STATE/images/$name"
  echo "${ref#*@}" > "$STATE/images/$name.digest"
  rm -rf "$tmp"
  stamp "image-$name" "$ref"
}

# The getppid workload's rootfs holds only its static init, cmd/sb-getppid, and the empty dirs
# that the bundle mounts on. It is rebuilt whenever the binary changes.
install_getppid() {
  local pin tmp=$STATE/images/.tmp-getppid
  pin=$(digest sha256sum "$SB_GETPPID")
  if stamped getppid "$pin" && [[ -x $STATE/images/getppid/rootfs/sb-getppid ]]; then return 0; fi
  unstamp getppid
  fresh "$tmp"
  mkdir -p "$tmp/rootfs/proc" "$tmp/rootfs/dev" "$tmp/rootfs/sys" "$tmp/rootfs/tmp"
  install -m 0755 "$SB_GETPPID" "$tmp/rootfs/sb-getppid"
  rm -rf "$STATE/images/getppid"
  mv "$tmp" "$STATE/images/getppid"
  stamp getppid "$pin"
}

# FlameGraph scripts (CDDL-1.0) stay in the VM; we only commit the SVGs they produce.
# flame.sh runs them as root, so they come from a pinned commit.
install_flamegraph() {
  local tmp=$STATE/FlameGraph.tmp
  if stamped flamegraph "$FLAMEGRAPH_COMMIT" && [[ -d $STATE/FlameGraph ]]; then return 0; fi
  unstamp flamegraph
  fresh "$tmp"
  git -C "$tmp" init -q
  git -C "$tmp" fetch -q --depth 1 https://github.com/brendangregg/FlameGraph "$FLAMEGRAPH_COMMIT"
  git -C "$tmp" checkout -q FETCH_HEAD
  rm -rf "$STATE/FlameGraph"
  mv "$tmp" "$STATE/FlameGraph"
  stamp flamegraph "$FLAMEGRAPH_COMMIT"
}

main() {
  # Check for the agent and the getppid helper before the long steps. -trimpath and
  # -buildvcs=false keep the commit and local paths out of them, so their checksums, which pin
  # their rootfs, move only with their code.
  local f b
  for f in "$SB_AGENT" "$SB_GETPPID"; do
    b=${f##*/}
    b=${b%-linux-arm64}
    if [[ ! -f $f ]]; then
      echo "provision: no $f; build it on the Mac:" \
        "GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -o bin/$b-linux-arm64 ./cmd/$b" >&2
      return 1
    fi
  done
  mkdir -p "$STATE"/{dl,images,fc,stamps}
  stop_upgrades
  install_packages
  install_gvisor
  install_firecracker
  install_fc_guest
  fetch_image python "$PY_IMAGE"
  fetch_image node "$NODE_IMAGE"
  install_getppid
  install_flamegraph
  echo "provisioned: $(runc --version | head -1); $(crun --version | head -1); $(runsc --version | head -1); $(firecracker --version | head -1)"
}

# hack/provision_test.go sources this file for its pins and steps, without running them.
if [[ ${BASH_SOURCE[0]} == "$0" ]]; then main; fi
